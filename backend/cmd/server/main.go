package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	log "qiuqiu/internal/observability"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"qiuqiu/internal/asr"
	"qiuqiu/internal/auth"
	"qiuqiu/internal/companion"
	"qiuqiu/internal/config"
	"qiuqiu/internal/contextasm"
	"qiuqiu/internal/conversation"
	"qiuqiu/internal/datasource"
	"qiuqiu/internal/directordraft"
	"qiuqiu/internal/interaction"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/memorycontrol"
	"qiuqiu/internal/memoryindex"
	"qiuqiu/internal/modelgateway"
	"qiuqiu/internal/observation"
	"qiuqiu/internal/operatorwrite"
	"qiuqiu/internal/privacy"
	"qiuqiu/internal/relationship"
	"qiuqiu/internal/tts"
	"qiuqiu/internal/ws"

	"github.com/joho/godotenv"
)

type speechRecognizer interface {
	Transcribe(ctx context.Context, audio []byte, hints []string) (*asr.Result, error)
}

type speechSynthesizer interface {
	Synthesize(ctx context.Context, text, voiceID string) (*tts.SynthesizeResult, error)
}

type todayFixturesClient interface {
	GetTodayFixturesContext(context.Context) ([]datasource.Fixture, error)
}

type scheduleFixturesClient interface {
	todayFixturesClient
	GetFixturesContext(context.Context, time.Time, time.Time, string) ([]datasource.Fixture, error)
}

type apiSportsScheduleReader struct {
	client todayFixturesClient
}

func main() {
	_ = godotenv.Load()
	log.Init("qiuqiu-server")
	defer func() { _ = log.Shutdown(context.Background()) }()
	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		log.Fatal(err)
	}
	privacy.SetRetentionDays(cfg.PrivacyRetentionDays)

	// AI clients
	llmClient := newTextLLMClient(cfg)
	var textGateway *modelgateway.Gateway
	if llmClient != nil {
		textGateway = modelgateway.New(llmClient, cfg.MiMoModel, cfg.CompanionRealizerModel)
	}
	embeddingGateway := textGateway
	if embeddingGateway == nil && cfg.EmbeddingConfigured() {
		embeddingGateway = modelgateway.New(nil, cfg.MiMoModel, cfg.CompanionRealizerModel)
	}
	if embeddingGateway != nil {
		embeddingGateway.ConfigureEmbedding(modelgateway.EmbeddingConfig{
			BaseURL: cfg.EmbeddingBaseURL,
			APIKey:  cfg.EmbeddingAPIKey,
			Model:   cfg.EmbeddingModel,
			Timeout: cfg.EmbeddingTimeout(),
		})
	}
	ttsClient := configuredSpeechSynthesizer(cfg)
	asrClient := asr.NewClient(cfg.MiMoAPIKey).WithBaseURL(cfg.MiMoBaseURL).WithModel("mimo-v2.5-asr")
	var draftExtractor directordraft.TextGenerator
	if textGateway != nil {
		draftExtractor = textGateway.Client(modelgateway.RoleDirector)
	}
	directorDrafts := directordraft.NewService(asrClient, directordraft.NewLLMExtractor(draftExtractor))

	var sessionStore auth.Store = auth.NewMemoryStore()
	var sessionStoreCloser func()
	if cfg.DatabaseURL != "" {
		postgresSessionStore, err := auth.OpenPostgresStore(context.Background(), cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("postgres session store: %v", err)
		}
		sessionStore = postgresSessionStore
		sessionStoreCloser = postgresSessionStore.Close
	}
	sessionManager, err := auth.NewManager(sessionStore, cfg.SessionSigningKey)
	if err != nil {
		log.Fatalf("session manager: %v", err)
	}
	if sessionStoreCloser != nil {
		defer sessionStoreCloser()
	}
	hub := ws.NewHub(cfg).WithSessionAuthenticator(sessionManager)
	storeOptions := []matchstate.StoreOption{matchstate.WithFactLedgerPublicReads(cfg.FactLedgerPublicReads)}
	var matchStore matchstate.Repository = matchstate.NewStore(storeOptions...)
	if cfg.DatabaseURL != "" {
		postgresStore, err := matchstate.OpenPostgresStore(context.Background(), cfg.DatabaseURL, "migrations", storeOptions...)
		if err != nil {
			log.Fatalf("postgres match store: %v", err)
		}
		defer postgresStore.Close()
		matchStore = postgresStore
		log.Printf("match store: postgresql")
	} else {
		log.Printf("match store: memory")
	}
	if registrar, ok := matchStore.(matchstate.FactProjectionAuditRegistrar); ok {
		var projectionAuditMu sync.Mutex
		projectionAuditSignatures := make(map[string]string)
		registrar.SetFactProjectionAuditObserver(func(audit matchstate.FactProjectionAudit) {
			differences, _ := json.Marshal(audit.Differences)
			differenceHash := sha256.Sum256(differences)
			signature := fmt.Sprintf(
				"%s|%d-%d|%d-%d|%s|%x",
				strings.Join(audit.Mismatches, ","),
				audit.LegacyScore.Home, audit.LegacyScore.Away,
				audit.ProjectedScore.Home, audit.ProjectedScore.Away,
				audit.Error,
				differenceHash,
			)
			projectionAuditMu.Lock()
			if projectionAuditSignatures[audit.MatchID] == signature {
				projectionAuditMu.Unlock()
				return
			}
			projectionAuditSignatures[audit.MatchID] = signature
			projectionAuditMu.Unlock()
			log.Printf(
				"fact projection shadow mismatch match=%q fields=%v legacy=%d-%d projected=%d-%d difference_hash=%x error=%q",
				audit.MatchID, audit.Mismatches,
				audit.LegacyScore.Home, audit.LegacyScore.Away,
				audit.ProjectedScore.Home, audit.ProjectedScore.Away,
				differenceHash,
				audit.Error,
			)
		})
	}
	outboxCtx, outboxCancel := context.WithCancel(context.Background())
	defer outboxCancel()
	outboxRunner, _ := matchStore.(matchstate.OutboxRunner)
	var privacyStore privacy.Store = privacy.NewMemoryStore()
	var privacyStoreCloser func()
	if cfg.DatabaseURL != "" {
		postgresPrivacyStore, err := privacy.OpenPostgresStore(context.Background(), cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("postgres privacy store: %v", err)
		}
		privacyStore = postgresPrivacyStore
		privacyStoreCloser = postgresPrivacyStore.Close
	}
	if privacyStoreCloser != nil {
		defer privacyStoreCloser()
	}
	privacyService := privacy.NewService(privacyStore)
	cleanupCtx, cleanupCancel := context.WithCancel(context.Background())
	defer cleanupCancel()
	go runPrivacyCleanup(cleanupCtx, privacyService)
	operatorWrites := operatorwrite.NewMemoryService()
	if cfg.DatabaseURL != "" {
		postgresOperatorWrites, err := operatorwrite.OpenPostgresService(context.Background(), cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("postgres operator idempotency store: %v", err)
		}
		operatorWrites = postgresOperatorWrites
	}
	defer operatorWrites.Close()
	var sportsClient datasource.EventsClient
	if cfg.APISportsAPIKey != "" {
		sportsClient = datasource.NewClient(cfg.APISportsAPIKey).WithBaseURL(cfg.APISportsBaseURL)
	}
	sourceManager := datasource.NewManager(context.Background(), matchStore, sportsClient, datasource.ManagerConfig{})
	defer sourceManager.Close()
	companionTools := companion.NewRepositoryMemoryTools(matchStore)
	var traceReader companion.TraceReader = companionTools
	var demoResetter companion.DemoResetter = companionTools
	if cfg.DatabaseURL != "" {
		traceWriter, err := companion.OpenPostgresTraceWriter(context.Background(), cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("postgres trace writer: %v", err)
		}
		defer traceWriter.Close()
		traceReader = traceWriter
		companionTools.WithTurnReader(traceWriter)
		demoResetter = traceWriter
		companionTools.WithTraceWriter(traceWriter)
	}
	var observationCoordinator observation.Coordinator
	if cfg.PendingObservationCoordination {
		observationCoordinator = observation.NewMemoryCoordinator()
		if cfg.DatabaseURL != "" {
			postgresObservationCoordinator, err := observation.OpenPostgresCoordinator(context.Background(), cfg.DatabaseURL)
			if err != nil {
				log.Fatalf("postgres observation coordinator: %v", err)
			}
			defer postgresObservationCoordinator.Close()
			observationCoordinator = postgresObservationCoordinator
		}
		go runObservationExpiry(cleanupCtx, observationCoordinator)
	}
	companionAgent := companion.NewAgent(companionTools)
	interactionLedger := interaction.Ledger(interaction.NewMemoryLedger())
	var interactionLedgerCloser func()
	if cfg.DatabaseURL != "" {
		postgresInteractionLedger, err := interaction.OpenPostgresLedger(context.Background(), cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("postgres interaction ledger: %v", err)
		}
		interactionLedger = postgresInteractionLedger
		interactionLedgerCloser = postgresInteractionLedger.Close
	}
	if interactionLedgerCloser != nil {
		defer interactionLedgerCloser()
	}
	companionAgent.WithInteractionLedger(interactionLedger)
	if reader, ok := sportsClient.(scheduleFixturesClient); ok {
		companionAgent.WithScheduleReader(apiSportsScheduleReader{client: reader})
	} else if reader, ok := sportsClient.(todayFixturesClient); ok {
		companionAgent.WithScheduleReader(apiSportsScheduleReader{client: reader})
	}
	if observationCoordinator != nil {
		companionAgent.WithObservationCoordinator(observationCoordinator)
		companionAgent.WithObservationReconcileWindow(func(matchID, eventType string) time.Duration {
			return sourceManager.ObservationReconcileWindow(matchID, observation.DefaultReconcileWindow(eventType))
		})
	}
	var relationshipRepository relationship.StateRepository = relationship.NewMemoryRepository()
	if cfg.DatabaseURL != "" {
		postgresRelationshipRepository, err := relationship.OpenPostgresRepository(context.Background(), cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("relationship repository: %v", err)
		}
		defer postgresRelationshipRepository.Close()
		relationshipRepository = postgresRelationshipRepository
	}
	var memoryIndexStore memoryindex.Store = memoryindex.NewMemoryStore()
	if cfg.DatabaseURL != "" {
		postgresMemoryIndex, err := memoryindex.OpenPostgresStore(context.Background(), cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("relationship memory index store: %v", err)
		}
		defer postgresMemoryIndex.Close()
		memoryIndexStore = postgresMemoryIndex
	}
	memoryIndexService := memoryindex.NewService(memoryIndexStore, memoryindex.NewGatewayEmbedder(embeddingGateway)).
		WithEmbedTimeout(cfg.EmbeddingTimeout())
	director := relationship.NewDirector(relationshipRepository).
		WithRecallConfig(relationship.RecallConfig{
			Enabled:             cfg.MemoryRecallEnabled,
			TopK:                cfg.MemoryRecallTopK,
			MaxPerKind:          cfg.MemoryRecallMaxPerKind,
			MinScore:            cfg.MemoryRecallMinScore,
			RRFK:                cfg.MemoryRecallRRFK,
			VectorWeight:        cfg.MemoryRecallVectorWeight,
			LexicalWeight:       cfg.MemoryRecallLexicalWeight,
			HalfLifeDays:        cfg.MemoryRecallHalfLifeDays,
			EpisodeHalfLifeDays: cfg.MemoryRecallHalfLifeDays * 2,
		}).
		WithMemoryRecallIndex(memoryIndexService).
		WithMemoryIndexSync(memoryIndexService).
		WithMatchEpisodeTTL(time.Duration(cfg.MatchEpisodeTTLDays) * 24 * time.Hour)
	companionAgent.WithDirector(director)
	memoryControlService := memorycontrol.NewService(director, interactionLedger, privacyService)
	if cfg.MemoryRecallEnabled {
		go func() {
			rebuildCtx, rebuildCancel := context.WithTimeout(cleanupCtx, 30*time.Second)
			defer rebuildCancel()
			rebuilt, err := relationship.RebuildMemoryIndexForAllUsers(rebuildCtx, relationshipRepository, memoryIndexService, time.Now().UTC())
			if err != nil {
				log.Printf("relationship memory index rebuild error: %v", err)
			} else if rebuilt > 0 {
				log.Printf("relationship memory index rebuilt users=%d", rebuilt)
			}
		}()
	}
	relationshipResetter, _ := relationshipRepository.(relationship.MatchResetter)
	observationResetter, _ := observationCoordinator.(observation.MatchResetter)
	demoResetter = demoStateResetter{traces: demoResetter, relationships: relationshipResetter, observations: observationResetter}
	if textGateway != nil {
		realizer := companion.NewLLMReplyRealizer(textGateway.Client(modelgateway.RoleRealizer)).
			WithContextPolicy(contextasm.Policy{TargetTokens: cfg.ContextTargetTokens, HardTokens: cfg.ContextHardTokens})
		if bundle := loadRealizerPromptBundle(); bundle != nil {
			realizer.WithSystemPrompt(bundle.File("realizer_system"))
			version, hash, source := bundle.Provenance()
			realizer.WithPromptProvenance(version, hash, source)
			if source == "fallback" {
				log.Printf("prompt bundle fallback: %s", bundle.FallbackReason)
			}
		}
		companionAgent.WithRealizer(realizer, cfg.CompanionRealizerTimeout())
	}
	if registrar, ok := matchStore.(matchstate.EventObserverRegistrar); ok && observationCoordinator != nil {
		registrar.SetEventObserver(func(event matchstate.MatchEvent) error {
			observationCtx, observationCancel := context.WithTimeout(cleanupCtx, 5*time.Second)
			defer observationCancel()
			_, err := companionAgent.HandleObservationFactChanged(observationCtx, event, time.Now().UTC())
			return err
		})
	}
	if outboxRunner != nil {
		go outboxRunner.RunOutbox(outboxCtx)
	}

	mux := http.NewServeMux()
	watchSessions := conversation.NewWatchSessionRegistry(context.Background(), conversation.Config{})
	defer watchSessions.Close()
	var deliveryStore *conversation.PostgresDeliveryStore
	if cfg.DatabaseURL != "" {
		var err error
		deliveryStore, err = conversation.OpenPostgresDeliveryStore(context.Background(), cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("postgres delivery ledger: %v", err)
		}
		defer deliveryStore.Close()
		watchSessions.WithStore(deliveryStore)
	}
	mux.HandleFunc("/health", hub.HandleHealth)
	mux.HandleFunc("/ready", handleReadiness(cfg, matchStore, llmClient, asrClient, ttsClient))
	mux.HandleFunc("/api/sessions/", handleSessionAPI(sessionManager, cfg))
	mux.HandleFunc("/api/me/", handlePrivacyAPI(sessionManager, cfg, privacyService, memoryControlService))
	mux.HandleFunc("/api/matches/catalog", handleMatchCatalog(matchStore, cfg))
	mux.HandleFunc("/api/matches/", handleMatchAPIWithRuntime(matchStore, traceReader, demoResetter, cfg, llmClient, sourceManager, directorDrafts, interactionLedger, operatorWrites))
	fs := http.StripPrefix("/live2d-assets/", http.FileServer(http.Dir("../client/assets/live2d")))
	mux.HandleFunc("/live2d-assets/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		if r.URL.Path == "/live2d-assets/operator-live-state.js" {
			noCache(w)
		}
		if r.Method == "OPTIONS" {
			w.WriteHeader(200)
			return
		}
		fs.ServeHTTP(w, r)
	})
	mux.HandleFunc("/live2d.html", func(w http.ResponseWriter, r *http.Request) {
		noCache(w)
		http.ServeFile(w, r, "../client/assets/live2d/live2d.html")
	})
	mux.HandleFunc("/operator.html", func(w http.ResponseWriter, r *http.Request) {
		noCache(w)
		http.ServeFile(w, r, "../client/assets/live2d/operator.html")
	})
	registerDevelopmentPages(mux, cfg.Environment, "../client/assets/live2d")
	webApp := http.FileServer(http.Dir(resolveWebAppDir()))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/app.html" {
			http.Redirect(w, r, "/", http.StatusPermanentRedirect)
			return
		}
		if r.URL.Path == "/" || filepath.Ext(r.URL.Path) == ".html" {
			noCache(w)
		}
		webApp.ServeHTTP(w, r)
	})

	mux.HandleFunc("/ws/match/", func(w http.ResponseWriter, r *http.Request) {
		conn, release, claims, err := hub.UpgradeWithIdentity(w, r)
		if err != nil {
			return
		}
		defer release()
		defer conn.Close()
		writer := &wsWriter{conn: conn}
		identity := newConnectionIdentity(claims.Subject)

		matchIDStr := r.URL.Path[len("/ws/match/"):]
		matchEvents, unsubscribe := matchStore.Subscribe(matchIDStr)
		defer unsubscribe()
		var clockUpdates <-chan matchstate.MatchClock
		if clockStore, ok := matchStore.(matchstate.ClockRepository); ok {
			var unsubscribeClock func()
			clockUpdates, unsubscribeClock = clockStore.SubscribeClock(matchIDStr)
			defer unsubscribeClock()
		}

		connectionCtx, connectionCancel := context.WithCancel(r.Context())
		defer connectionCancel()
		connectionCtx, connectionSpan := log.StartSpan(connectionCtx, "ws.connection", "matchId", matchIDStr)
		defer connectionSpan.End(nil)
		sessionUserID := identity.Get()
		if sessionUserID == "" {
			sessionUserID = "connection:" + strconv.FormatInt(time.Now().UnixNano(), 10)
		}
		watchSession := watchSessions.Acquire(sessionUserID, matchIDStr)
		defer func() { watchSessions.Release(watchSession.UserID, watchSession.MatchID) }()
		deliveryTracker := newReplyDeliveryTrackerWithLedger(watchSession.Ledger())
		responseDelivery := newResponseDeliveryService(writer, companionAgent, ttsClient, deliveryTracker, cfg.VoiceStreamingEnabled)
		firstMeetingCoordinator := conversation.NewFirstMeetingCoordinator(companionAgent, responseDelivery)
		conversationScheduler := watchSession.Scheduler()
		var scheduleLookups scheduleLookupLifecycle
		defer scheduleLookups.Cancel()
		proactiveGate := conversation.NewProactiveGate()
		var userSpeaking atomic.Bool
		var userTurnActive atomic.Bool
		defer func() {
			for _, pending := range deliveryTracker.Drain() {
				cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 3*time.Second)
				if err := observeReplyDelivery(cleanupCtx, companionAgent, pending.Trace, pending.UserID, pending.MatchID, "interrupted", time.Now().UTC()); err != nil {
					log.Printf("relationship interrupted delivery cleanup error: %v", err)
				}
				cleanupCancel()
			}
		}()
		scheduleRecoveredObservations := func(userID string) int {
			now := time.Now().UTC()
			responses, err := companionAgent.RecoverObservationFollowUps(connectionCtx, userID, matchIDStr, now)
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					log.Printf("observation recovery error: %v", err)
				}
				return 0
			}
			followUps := observationFollowUpsForUser(responses, userID, now)
			for _, followUp := range followUps {
				followUp := followUp
				ttl := time.Until(followUp.Resolution.FollowUpDeadline)
				conversationScheduler.SubmitProactive(followUp.Resolution.DeliveryKey, conversation.UrgencyCritical, ttl, func(replyCtx context.Context, playback conversation.Playback) {
					_, err := responseDelivery.Deliver(replyCtx, conversation.ResponseDeliveryRequest{
						Reply: followUp.Reply, Trace: followUp.Trace, Presentation: followUp.Presentation,
						Source: "observation_resolution", EventID: followUp.Resolution.FactID,
						DeliveryKey: followUp.Resolution.DeliveryKey, Critical: true, TTL: ttl,
					}, playback)
					if err != nil && !errors.Is(err, context.Canceled) {
						log.Printf("observation response delivery error: %v", err)
					}
				})
			}
			return len(followUps)
		}

		writer.SendJSON(map[string]interface{}{
			"type": "match_snapshot",
			"data": clientSnapshot(matchStore.PublicSnapshot(matchIDStr)),
		})
		if clockStore, ok := matchStore.(matchstate.ClockRepository); ok {
			writer.SendJSON(map[string]interface{}{
				"type": "match_clock",
				"data": clockStore.Clock(matchIDStr),
			})
		}
		if userID := identity.Get(); userID != "" {
			scheduleRecoveredObservations(userID)
		}
		go func() {
			deliveredEventKeys := make(map[string]struct{})
			deliveredEventOrder := make([]string, 0, 512)
			for {
				select {
				case <-connectionCtx.Done():
					return
				case clock := <-clockUpdates:
					writer.SendJSON(map[string]interface{}{
						"type": "match_clock",
						"data": clock,
					})
					writer.SendJSON(map[string]interface{}{
						"type": "match_snapshot",
						"data": clientSnapshot(matchStore.PublicSnapshot(matchIDStr)),
					})
				case ev := <-matchEvents:
					eventKey := matchstate.DeliveryKey(ev)
					if _, duplicate := deliveredEventKeys[eventKey]; duplicate {
						continue
					}
					deliveredEventKeys[eventKey] = struct{}{}
					deliveredEventOrder = append(deliveredEventOrder, eventKey)
					if len(deliveredEventOrder) > 512 {
						delete(deliveredEventKeys, deliveredEventOrder[0])
						deliveredEventOrder = deliveredEventOrder[1:]
					}
					snapshot := matchStore.PublicSnapshot(matchIDStr)
					userID := identity.Get()
					followUpCount := scheduleRecoveredObservations(userID)
					if !matchstate.IsPublicFact(ev) {
						writer.SendJSON(map[string]interface{}{
							"type": "match_snapshot",
							"data": clientSnapshot(snapshot),
						})
						if ev.FactStatus == matchstate.FactStatusRevoked {
							writer.SendJSON(matchFactRetractedMessage(ev))
							if userID := identity.Get(); userID != "" {
								if err := companionAgent.ObserveEpisodeFactChange(connectionCtx, userID, ev, time.Now().UTC()); err != nil {
									log.Printf("match episode revocation update error: %v", err)
								}
							}
						}
						continue
					}
					writer.SendJSON(map[string]interface{}{
						"type":        "match_event",
						"data":        ev,
						"snapshot":    clientSnapshot(snapshot),
						"deliveryKey": eventKey,
					})
					if ev.Visibility == "public" && ev.Status == "active" {
						if followUpCount > 0 {
							continue
						}
						userID := identity.Get()
						if userID == "" {
							userID = identity.Wait(connectionCtx)
							if userID == "" {
								return
							}
						}
						policy := matchStore.Config(matchIDStr).Automation
						critical := proactiveUrgency(ev.EventType) == conversation.UrgencyCritical
						now := time.Now()
						allowed := proactiveGate.Allow(policy, ev.EventType, critical, now)
						if hasEventTag(ev, "proactive=quiet") {
							allowed = false
						} else if hasEventTag(ev, "proactive=manual") {
							allowed = proactiveGate.AllowManual(now)
						}
						response, err := companionAgent.HandleMatchEvent(connectionCtx, companion.MatchEventRequest{
							UserID:                userID,
							Event:                 ev,
							Snapshot:              snapshot,
							OutputAllowed:         allowed,
							Critical:              critical,
							Manual:                hasEventTag(ev, "proactive=manual"),
							UserSpeaking:          userSpeaking.Load() || userTurnActive.Load(),
							NormalCooldownSeconds: policy.CooldownSeconds,
							Now:                   now,
						})
						if err != nil {
							log.Printf("match turn planning error: %v", err)
							continue
						}
						if response.Presentation.Expression != "" {
							writer.SendJSON(map[string]interface{}{
								"type":        "presentation",
								"data":        response.Presentation,
								"eventId":     ev.ID,
								"deliveryKey": eventKey,
								"source":      "match_reaction",
							})
						}
						if strings.TrimSpace(response.Reply) == "" {
							continue
						}
						urgency, ttl := proactiveSchedule(response.Decision, ev.EventType)
						conversationScheduler.SubmitProactive(eventKey, urgency, ttl, func(replyCtx context.Context, playback conversation.Playback) {
							_, err := responseDelivery.Deliver(replyCtx, conversation.ResponseDeliveryRequest{
								Reply: response.Reply, Trace: response.Trace, Presentation: response.Presentation,
								Source: "match_reaction", EventID: ev.ID, DeliveryKey: eventKey,
								Critical: urgency == conversation.UrgencyCritical, TTL: ttl,
							}, playback)
							if err != nil && !errors.Is(err, context.Canceled) {
								log.Printf("match response delivery error: %v", err)
							}
						})
					}
				}
			}
		}()

		submitUserTurn := func(userID, text, audioB64, signalID, asrProvider, timezone string) {
			if normalizedSignalID := strings.TrimSpace(signalID); normalizedSignalID != "" {
				signalKey := strings.Join([]string{userID, matchIDStr, normalizedSignalID}, "\x00")
				if !submittedUserSignals.Claim(signalKey, time.Now()) {
					return
				}
			}
			turnGeneration := scheduleLookups.BeginTurn()
			writer.SendJSON(map[string]interface{}{
				"type":       "interrupt",
				"expression": "listening",
			})
			userTurnActive.Store(true)
			conversationScheduler.SubmitUser(func(replyCtx context.Context, playback conversation.Playback) {
				defer userTurnActive.Store(false)
				replyCtx, turnSpan := log.StartSpan(replyCtx, "turn.handle", "matchId", matchIDStr, "userId", userID, "signalId", signalID)
				defer turnSpan.End(nil)
				var progressive *progressiveTurnDelivery
				if cfg.VoiceStreamingEnabled && responseDelivery.CanStreamProgressively() {
					progressive = newProgressiveTurnDelivery(replyCtx, responseDelivery, userID, matchIDStr, "conversation", "", "")
					defer progressive.Discard()
				}
				var streamHooks *companion.ReplyStreamHooks
				if progressive != nil {
					streamHooks = progressive.hooks()
				}
				result, err := handleVoiceTurnWithFactRefresh(
					func() matchstate.Snapshot { return matchStore.PublicSnapshot(matchIDStr) },
					func(turnText, turnAudio, factRefresh string) (voiceSessionResult, error) {
						options := voiceSessionOptions{ProgressiveSchedule: true, Timezone: timezone, FactRefresh: factRefresh}
						if factRefresh == "" {
							options.Stream = streamHooks
						}
						if strings.TrimSpace(asrProvider) != "" {
							return handleTranscribedVoiceSessionWithSignalIDOptions(
								replyCtx,
								companionAgent,
								nil,
								matchIDStr,
								userID,
								turnText,
								asrProvider,
								time.Now(),
								signalID,
								options,
							)
						}
						return handleVoiceSessionWithSignalIDOptions(replyCtx, companionAgent, asrClient, nil, matchIDStr, userID, turnText, turnAudio, time.Now(), signalID, options)
					},
					func(observationID string) bool {
						if err := companionAgent.SuppressObservationFollowUp(replyCtx, observationID, time.Now().UTC()); err != nil {
							log.Printf("observation in-band suppression error: %v", err)
							return false
						}
						return true
					},
					text,
					audioB64,
				)
				if err != nil {
					state := "failed"
					if errors.Is(err, context.Canceled) {
						state = "interrupted"
						cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 3*time.Second)
						_ = observeReplyDelivery(cleanupCtx, companionAgent, result.Trace, userID, matchIDStr, state, time.Now().UTC())
						cleanupCancel()
						return
					}
					cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 3*time.Second)
					_ = observeReplyDelivery(cleanupCtx, companionAgent, result.Trace, userID, matchIDStr, state, time.Now().UTC())
					cleanupCancel()
					log.Printf("companion voice reply error: %v", err)
					if result.ASRError != "" {
						writer.SendJSON(map[string]interface{}{"type": "voice_status", "state": "failed", "reason": result.ASRError})
					}
					return
				}
				if replyCtx.Err() != nil {
					cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 3*time.Second)
					_ = observeReplyDelivery(cleanupCtx, companionAgent, result.Trace, userID, matchIDStr, "interrupted", time.Now().UTC())
					cleanupCancel()
					return
				}
				turnSpan.SetAttribute("traceId", result.Trace.ID)
				turnSpan.SetAttribute("intent", string(result.Trace.Intent))
				turnSpan.SetAttribute("reason", result.Trace.Reason)
				log.Info("turn.completed", "traceId", result.Trace.ID, "matchId", matchIDStr, "userId", userID, "intent", string(result.Trace.Intent), "reason", result.Trace.Reason, "latencyMs", result.Trace.LatencyMS)
				if result.ASRError != "" {
					writer.SendJSON(map[string]interface{}{"type": "voice_status", "state": "text_fallback", "reason": result.ASRError})
				}
				if result.Trace.TalkativenessChanged && result.Trace.Talkativeness != "" {
					writer.SendJSON(map[string]interface{}{
						"type":          "preferences",
						"talkativeness": result.Trace.Talkativeness,
						"source":        "control_command",
					})
				}
				if strings.TrimSpace(result.Reply) == "" {
					cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 3*time.Second)
					_ = observeReplyDelivery(cleanupCtx, companionAgent, result.Trace, userID, matchIDStr, "skipped", time.Now().UTC())
					cleanupCancel()
					return
				}
				var deliveryErr error
				deliveredProgressively := false
				if progressive != nil && (progressive.HasRevisions() || progressive.Suppressed()) {
					deliveryResult, progressiveErr := progressive.Result()
					deliveredProgressively = true
					deliveryErr = progressiveErr
					if progressive.HasRevisions() {
						applyVoiceDeliveryResult(&result.Trace, deliveryResult)
						updateCtx, updateCancel := context.WithTimeout(context.Background(), 2*time.Second)
						if err := companionAgent.UpdateTrace(updateCtx, result.Trace); err != nil {
							log.Printf("progressive voice trace update error: %v", err)
						}
						updateCancel()
					}
					if result.ScheduleLookup != nil && replyCtx.Err() == nil {
						lookup := *result.ScheduleLookup
						if lookupCtx, started := scheduleLookups.Start(connectionCtx, turnGeneration, lookup.ID, lookup.ExpiresAt); started {
							go func() {
								response, resolveErr := companionAgent.ResolveScheduleLookup(lookupCtx, lookup)
								if resolveErr != nil {
									if !errors.Is(resolveErr, context.Canceled) && !errors.Is(resolveErr, context.DeadlineExceeded) && !errors.Is(resolveErr, companion.ErrScheduleLookupExpired) {
										log.Printf("schedule lookup error: %v", resolveErr)
									}
									return
								}
								if lookupCtx.Err() != nil || !scheduleLookups.IsCurrent(lookup.ID) {
									return
								}
								ttl := time.Until(lookup.ExpiresAt)
								if ttl <= 0 {
									scheduleLookups.Complete(lookup.ID)
									return
								}
								conversationScheduler.SubmitProactive(lookup.ID, conversation.UrgencyNormal, ttl, func(resultCtx context.Context, resultPlayback conversation.Playback) {
									if !scheduleLookups.Complete(lookup.ID) {
										return
									}
									_, err := responseDelivery.Deliver(resultCtx, conversation.ResponseDeliveryRequest{
										Reply: response.Reply, Trace: response.Trace, Presentation: response.Presentation,
										Source: "schedule_lookup", DeliveryKey: lookup.ID, TTL: ttl,
									}, resultPlayback)
									if err != nil && !errors.Is(err, context.Canceled) {
										log.Printf("schedule lookup delivery error: %v", err)
									}
								})
							}()
						}
					}
				}
				if !deliveredProgressively {
					_, deliveryErr = responseDelivery.Deliver(replyCtx, conversation.ResponseDeliveryRequest{
						Reply: result.Reply, Trace: result.Trace, Presentation: result.Presentation,
						Source: "conversation", DeliveryKey: result.Trace.ID, TTL: 30 * time.Second,
						AfterText: func(context.Context) error {
							if result.ScheduleLookup == nil || replyCtx.Err() != nil {
								return nil
							}
							lookup := *result.ScheduleLookup
							lookupCtx, started := scheduleLookups.Start(connectionCtx, turnGeneration, lookup.ID, lookup.ExpiresAt)
							if !started {
								return nil
							}
							go func() {
								response, resolveErr := companionAgent.ResolveScheduleLookup(lookupCtx, lookup)
								if resolveErr != nil {
									if !errors.Is(resolveErr, context.Canceled) && !errors.Is(resolveErr, context.DeadlineExceeded) && !errors.Is(resolveErr, companion.ErrScheduleLookupExpired) {
										log.Printf("schedule lookup error: %v", resolveErr)
									}
									return
								}
								if lookupCtx.Err() != nil || !scheduleLookups.IsCurrent(lookup.ID) {
									return
								}
								ttl := time.Until(lookup.ExpiresAt)
								if ttl <= 0 {
									scheduleLookups.Complete(lookup.ID)
									return
								}
								conversationScheduler.SubmitProactive(lookup.ID, conversation.UrgencyNormal, ttl, func(resultCtx context.Context, resultPlayback conversation.Playback) {
									if !scheduleLookups.Complete(lookup.ID) {
										return
									}
									_, err := responseDelivery.Deliver(resultCtx, conversation.ResponseDeliveryRequest{
										Reply: response.Reply, Trace: response.Trace, Presentation: response.Presentation,
										Source: "schedule_lookup", DeliveryKey: lookup.ID, TTL: ttl,
									}, resultPlayback)
									if err != nil && !errors.Is(err, context.Canceled) {
										log.Printf("schedule lookup delivery error: %v", err)
									}
								})
							}()
							return nil
						},
					}, playback)
				}
				if deliveryErr != nil {
					state := "failed"
					if errors.Is(deliveryErr, context.Canceled) {
						state = "interrupted"
					}
					cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 3*time.Second)
					_ = observeReplyDelivery(cleanupCtx, companionAgent, result.Trace, userID, matchIDStr, state, time.Now().UTC())
					cleanupCancel()
					if state == "failed" {
						log.Printf("conversation response delivery error: %v", deliveryErr)
					}
				}
			})
		}

		transcriptions := newTranscriptionSessions(
			connectionCtx,
			asrClient,
			asr.StreamOptions{},
			func(message map[string]interface{}) { _ = writer.SendJSON(message) },
			func(completion transcriptionCompletion) {
				submitUserTurn(completion.UserID, completion.Text, "", completion.SignalID, completion.Provider, completion.Timezone)
			},
		)
		defer transcriptions.Close()

		// Read loop
		go func() {
			defer connectionCancel()
			for {
				_, msg, err := conn.ReadMessage()
				if err != nil {
					return
				}
				var req map[string]interface{}
				if json.Unmarshal(msg, &req) != nil {
					continue
				}
				switch req["type"] {
				case "ping":
					writer.SendJSON(map[string]string{"type": "pong"})
				case "identify":
					requested := strings.TrimSpace(str(req, "userId"))
					if cfg.SessionAuthRequired() && requested != "" && requested != identity.Get() {
						writer.SendJSON(map[string]string{"type": "auth_error", "reason": "user identity does not match session"})
						return
					}
					if cfg.LegacyAuthAllowed() {
						identifiedUserID := identity.Set(str(req, "userId"))
						watchSession = watchSessions.Bind(watchSession, identifiedUserID, matchIDStr)
						deliveryTracker.BindLedger(watchSession.Ledger())
						conversationScheduler = watchSession.Scheduler()
						scheduleRecoveredObservations(identity.Get())
					}
				case "user_activity":
					speaking := str(req, "state") == "speaking"
					userSpeaking.Store(speaking)
					if speaking {
						scheduleLookups.Cancel()
						conversationScheduler.Interrupt()
					}
				case "session_opened":
					userID, identityMatches := connectionUserID(identity, cfg, str(req, "userId"))
					if !identityMatches {
						writer.SendJSON(map[string]string{"type": "auth_error", "reason": "user identity does not match session"})
						return
					}
					if userID == "" {
						continue
					}
					watchSession = watchSessions.Bind(watchSession, userID, matchIDStr)
					deliveryTracker.BindLedger(watchSession.Ledger())
					conversationScheduler = watchSession.Scheduler()
					if _, err := companionAgent.ObserveSession(connectionCtx, "session:"+userID+":"+matchIDStr, userID, matchIDStr, time.Now().UTC()); err != nil {
						log.Printf("relationship session observation error: %v", err)
					}
					scheduleRecoveredObservations(userID)
					recoverPendingDeliveries(connectionCtx, writer, watchSession, traceReader, userID, matchIDStr)

				case "session_closed":
					userID, identityMatches := connectionUserID(identity, cfg, str(req, "userId"))
					if !identityMatches {
						writer.SendJSON(map[string]string{"type": "auth_error", "reason": "user identity does not match session"})
						return
					}
					if userID != "" {
						watchSessions.Release(userID, matchIDStr)
					}
					writer.SendJSON(map[string]string{"type": "session_closed", "reason": str(req, "reason")})

				case "first_meeting":
					userID, identityMatches := connectionUserID(identity, cfg, str(req, "userId"))
					if !identityMatches {
						writer.SendJSON(map[string]string{"type": "auth_error", "reason": "user identity does not match session"})
						return
					}
					if userID == "" {
						continue
					}
					nickname := str(req, "nickname")
					favoriteTeam := str(req, "favoriteTeam")
					firstMeetingSignalID := fmt.Sprintf("first-meeting:%s:%s:%d", userID, matchIDStr, time.Now().UnixNano())
					conversationScheduler.SubmitProactive("first-meeting:"+userID, conversation.UrgencyNormal, 30*time.Second, func(replyCtx context.Context, playback conversation.Playback) {
						_, err := firstMeetingCoordinator.Handle(replyCtx, companion.FirstMeetingRequest{
							SignalID: firstMeetingSignalID, MatchID: matchIDStr, UserID: userID,
							Nickname: nickname, FavoriteTeam: favoriteTeam, Now: time.Now(),
						}, playback)
						if err != nil && !errors.Is(err, context.Canceled) {
							log.Printf("first meeting delivery error: %v", err)
						}
					})

				case "interrupt":
					scheduleLookups.Cancel()
					conversationScheduler.Interrupt()

					writer.SendJSON(map[string]interface{}{
						"type":       "interrupt",
						"expression": "listening",
					})

				case "set_preferences":
					userID, identityMatches := connectionUserID(identity, cfg, str(req, "userId"))
					if !identityMatches {
						writer.SendJSON(map[string]string{"type": "auth_error", "reason": "user identity does not match session"})
						return
					}
					if userID == "" {
						writer.SendJSON(map[string]interface{}{"type": "preferences", "talkativeness": "normal", "source": "guest"})
						continue
					}
					level := strings.TrimSpace(str(req, "talkativeness"))
					decision, prefErr := companionAgent.SetTalkativenessPreference(
						connectionCtx,
						fmt.Sprintf("preferences:%s:%s:%d", userID, matchIDStr, time.Now().UnixNano()),
						userID,
						matchIDStr,
						"set",
						level,
						time.Now().UTC(),
					)
					if prefErr != nil {
						log.Printf("set preferences error: %v", prefErr)
						continue
					}
					effective := decision.Relationship.Talkativeness
					if effective == "" {
						effective = "normal"
					}
					writer.SendJSON(map[string]interface{}{
						"type":          "preferences",
						"talkativeness": effective,
						"source":        "client",
					})
				case "user_speech":
					text := str(req, "text")
					audioB64 := str(req, "audio")
					userID, identityMatches := connectionUserID(identity, cfg, str(req, "userId"))
					if !identityMatches {
						writer.SendJSON(map[string]string{"type": "auth_error", "reason": "user identity does not match session"})
						return
					}
					if userID == "" {
						writer.SendJSON(map[string]interface{}{"type": "voice_status", "state": "failed", "reason": "identity required"})
						continue
					}
					generatedSignalID := fmt.Sprintf("turn_%s_%d", userID, time.Now().UnixNano())
					turnSignalID := stableSignalID(str(req, "signalId"), generatedSignalID)
					if level := strings.TrimSpace(str(req, "talkativeness")); level != "" {
						if decision, prefErr := companionAgent.SetTalkativenessPreference(
							connectionCtx,
							turnSignalID+":preferences",
							userID,
							matchIDStr,
							"set",
							level,
							time.Now().UTC(),
						); prefErr == nil {
							writer.SendJSON(map[string]interface{}{
								"type":          "preferences",
								"talkativeness": decision.Relationship.Talkativeness,
								"source":        "client",
							})
						}
					}
					submitUserTurn(userID, text, audioB64, turnSignalID, "", strings.TrimSpace(str(req, "timezone")))
				case "asr_start":
					userID, identityMatches := connectionUserID(identity, cfg, str(req, "userId"))
					if !identityMatches {
						writer.SendJSON(map[string]string{"type": "auth_error", "reason": "user identity does not match session"})
						return
					}
					utteranceID := strings.TrimSpace(str(req, "utteranceId"))
					generatedSignalID := fmt.Sprintf("turn_%s_%d", userID, time.Now().UnixNano())
					signalID := stableSignalID(str(req, "signalId"), generatedSignalID)
					if level := strings.TrimSpace(str(req, "talkativeness")); level != "" && userID != "" {
						if decision, prefErr := companionAgent.SetTalkativenessPreference(
							connectionCtx,
							signalID+":preferences",
							userID,
							matchIDStr,
							"set",
							level,
							time.Now().UTC(),
						); prefErr == nil {
							writer.SendJSON(map[string]interface{}{
								"type":          "preferences",
								"talkativeness": decision.Relationship.Talkativeness,
								"source":        "client",
							})
						}
					}
					if err := validateTranscriptionStart(req); err != nil {
						writer.SendJSON(transcriptErrorMessage(utteranceID, err, false))
						continue
					}
					if err := transcriptions.Start(utteranceID, signalID, userID, strings.TrimSpace(str(req, "timezone")), voiceRecognitionHints(matchStore.Config(matchIDStr))); err != nil {
						writer.SendJSON(transcriptErrorMessage(utteranceID, err, false))
					}
				case "asr_chunk":
					utteranceID := strings.TrimSpace(str(req, "utteranceId"))
					sequence, ok := intField(req, "sequence")
					audio, err := base64.StdEncoding.DecodeString(str(req, "audio"))
					if !ok || err != nil || len(audio) == 0 || len(audio)%2 != 0 {
						_ = transcriptions.Cancel(utteranceID)
						writer.SendJSON(transcriptErrorMessage(utteranceID, errors.New("invalid audio chunk"), false))
						continue
					}
					if err := transcriptions.Append(utteranceID, sequence, audio); err != nil {
						writer.SendJSON(transcriptErrorMessage(utteranceID, err, false))
					}
				case "asr_finish":
					utteranceID := strings.TrimSpace(str(req, "utteranceId"))
					if err := transcriptions.Finish(utteranceID); err != nil {
						writer.SendJSON(transcriptErrorMessage(utteranceID, err, false))
					}
				case "asr_cancel":
					utteranceID := strings.TrimSpace(str(req, "utteranceId"))
					_ = transcriptions.Cancel(utteranceID)
				case "voice_playback":
					traceID := strings.TrimSpace(str(req, "traceId"))
					state := strings.TrimSpace(str(req, "state"))
					if traceID == "" || state == "" {
						continue
					}
					updateCtx, updateCancel := context.WithTimeout(connectionCtx, 3*time.Second)
					userID := identity.Get()
					err := recordPlaybackStatus(updateCtx, traceReader, companionAgent, matchIDStr, traceID, userID, state)
					if err == nil {
						conversationScheduler.PlaybackChanged(traceID, state)
						deliveryTracker.Transition(traceID, deliveryStateForPlayback(state), time.Now().UTC())
						if terminalPlaybackState(state) {
							deliveryTracker.Remove(traceID)
						}
						if _, relationshipErr := companionAgent.Plan(updateCtx, companion.TurnInput{Kind: companion.TurnKindDelivery, Delivery: &companion.DeliveryInput{SignalID: "delivery:" + traceID + ":" + state, TraceID: traceID, UserID: userID, MatchID: matchIDStr, State: state, Purpose: "playback", Now: time.Now().UTC()}}); relationshipErr != nil && !errors.Is(relationshipErr, context.Canceled) {
							log.Printf("relationship delivery observation error: %v", relationshipErr)
						}
					}
					updateCancel()
					if err != nil && !errors.Is(err, context.Canceled) {
						log.Printf("voice playback trace update error: %v", err)
					}
				case "memory_control":
					if closeConnection := handleMemoryControlMessage(connectionCtx, writer, identity, cfg, memoryControlService, req); closeConnection {
						return
					}
				case "reply_displayed":
					traceID := strings.TrimSpace(str(req, "traceId"))
					userID := identity.Get()
					if traceID == "" || userID == "" {
						continue
					}
					updateCtx, updateCancel := context.WithTimeout(connectionCtx, 3*time.Second)
					err := recordDisplayedReply(updateCtx, traceReader, companionAgent, matchIDStr, traceID, userID, time.Now().UTC())
					if err == nil {
						if _, ackErr := deliveryTracker.Ledger().AcknowledgeText(traceID, time.Now().UTC()); ackErr != nil && !errors.Is(ackErr, conversation.ErrDeliveryNotFound) {
							log.Printf("text acknowledgement error: %v", ackErr)
						}
						deliveryTracker.Transition(traceID, conversation.DeliveryTextDelivered, time.Now().UTC())
					}
					updateCancel()
					if err != nil && !errors.Is(err, context.Canceled) {
						log.Printf("reply display observation error: %v", err)
					}
				}
			}
		}()

		// Heartbeat
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-connectionCtx.Done():
				return
			case <-ticker.C:
				if claims.Subject != "" {
					if err := sessionManager.ValidateClaims(connectionCtx, claims); err != nil {
						writer.SendJSON(map[string]string{"type": "auth_error", "reason": "session expired or revoked"})
						connectionCancel()
						return
					}
				}
				if err := writer.Ping(); err != nil {
					connectionCancel()
					return
				}
			}
		}
	})

	addr := ":" + cfg.Port
	log.Printf("qiuqiu server starting on %s", addr)
	if err := serveWithGracefulShutdown(newHTTPServer(addr, mux), 10*time.Second); err != nil {
		log.Fatalf("server: %v", err)
	}
}
