package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"qiuqiu/internal/ambient"
	"qiuqiu/internal/asr"
	"qiuqiu/internal/auth"
	"qiuqiu/internal/companion"
	"qiuqiu/internal/config"
	"qiuqiu/internal/conversation"
	"qiuqiu/internal/datasource"
	"qiuqiu/internal/deliverykey"
	"qiuqiu/internal/directordraft"
	"qiuqiu/internal/embedding"
	"qiuqiu/internal/encyclopedia"
	"qiuqiu/internal/interaction"
	"qiuqiu/internal/journal"
	"qiuqiu/internal/knowledge"
	"qiuqiu/internal/llm"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/memory"
	"qiuqiu/internal/observation"
	"qiuqiu/internal/operatorauth"
	"qiuqiu/internal/operatorwrite"
	"qiuqiu/internal/privacy"
	"qiuqiu/internal/proactive"
	"qiuqiu/internal/relationship"
	"qiuqiu/internal/router"
	"qiuqiu/internal/runtimehealth"
	"qiuqiu/internal/speech"
	"qiuqiu/internal/structured"
	"qiuqiu/internal/tts"
	"qiuqiu/internal/ttssupply"
	"qiuqiu/internal/useraffect"
	"qiuqiu/internal/ws"

	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
)

type speechRecognizer interface {
	Transcribe(ctx context.Context, audio []byte, hints []string) (*asr.Result, error)
}

// speechSynthesizer 收敛为 tts.Synthesizer seam 的别名（ADR-0012 修订）：
// 供应商知识与表现选项都走 seam，本包不再自定义合成接口。
type speechSynthesizer = tts.Synthesizer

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

func (reader apiSportsScheduleReader) TodayFixtures(ctx context.Context) ([]companion.ScheduleMatch, error) {
	fixtures, err := reader.client.GetTodayFixturesContext(ctx)
	if err != nil {
		return nil, err
	}
	matches := make([]companion.ScheduleMatch, 0, len(fixtures))
	for _, fixture := range fixtures {
		matches = append(matches, companion.ScheduleMatch{
			HomeTeam: fixture.HomeTeam,
			AwayTeam: fixture.AwayTeam,
			Status:   fixture.Status,
		})
	}
	return matches, nil
}

func (reader apiSportsScheduleReader) Search(ctx context.Context, request companion.ScheduleSearchRequest) (companion.ScheduleSearchResult, error) {
	client, ok := reader.client.(scheduleFixturesClient)
	if !ok {
		return companion.ScheduleSearchResult{}, fmt.Errorf("schedule date-range search is unavailable")
	}
	fixtures, err := client.GetFixturesContext(ctx, request.From, request.To, request.Timezone)
	if err != nil {
		return companion.ScheduleSearchResult{}, err
	}
	result := companion.ScheduleSearchResult{
		Fixtures:  make([]companion.ScheduleMatch, 0, len(fixtures)),
		Source:    "api-sports",
		FetchedAt: time.Now().UTC(),
		Freshness: "fresh",
	}
	for _, fixture := range fixtures {
		if competition := strings.TrimSpace(request.Competition); competition != "" &&
			!strings.Contains(strings.ToLower(fixture.Competition), strings.ToLower(competition)) {
			continue
		}
		var homeScore, awayScore *int
		if fixture.HomeGoalKnown && fixture.AwayGoalKnown {
			home, away := fixture.HomeGoal, fixture.AwayGoal
			homeScore, awayScore = &home, &away
		}
		result.Fixtures = append(result.Fixtures, companion.ScheduleMatch{
			FixtureID:   strconv.Itoa(fixture.ID),
			HomeTeam:    fixture.HomeTeam,
			AwayTeam:    fixture.AwayTeam,
			Competition: fixture.Competition,
			KickoffAt:   fixture.KickoffAt,
			Status:      fixture.Status,
			HomeScore:   homeScore,
			AwayScore:   awayScore,
			Source:      fixture.Source,
			Freshness:   fixture.Freshness,
		})
	}
	return result, nil
}

type voiceSessionResult struct {
	Text           string
	Reply          string
	Trace          companion.Trace
	Presentation   relationship.PresentationPlan
	ScheduleLookup *companion.ScheduleLookup
	AudioData      []byte
	AudioMIME      string
	ASRError       string
	TTSError       string
}

func qiuqiuReplyData(text, traceID, source, eventID, deliveryKey string, presentation relationship.PresentationPlan) map[string]interface{} {
	data := map[string]interface{}{
		"text":    text,
		"traceId": traceID,
		"source":  source,
	}
	if eventID != "" {
		data["eventId"] = eventID
	}
	if deliveryKey != "" {
		data["deliveryKey"] = deliveryKey
	}
	if presentation.Expression != "" || presentation.Motion != "" || presentation.VoiceStyle != "" {
		data["presentation"] = presentation
	}
	return data
}

type demoStateResetter struct {
	traces        companion.DemoResetter
	relationships relationship.MatchResetter
	observations  observation.MatchResetter
}

func (resetter demoStateResetter) Reset(matchID string) error {
	if resetter.traces != nil {
		if err := resetter.traces.Reset(matchID); err != nil {
			return err
		}
	}
	if resetter.relationships != nil {
		if err := resetter.relationships.ResetMatch(matchID); err != nil {
			return err
		}
	}
	if resetter.observations != nil {
		return resetter.observations.ResetMatch(context.Background(), matchID)
	}
	return nil
}

func main() {
	runtimeCtx, runtimeCancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer runtimeCancel()
	var background sync.WaitGroup
	_ = godotenv.Load()
	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		log.Fatal(err)
	}
	privacy.SetRetentionDays(cfg.PrivacyRetentionDays)

	// AI clients
	llmClient := newTextLLMClient(cfg)
	// 语音供给三态装配（tts-supply-switch）：云腿照旧现役，本地腿按
	// QIUQIU_TTS_LOCAL_URL 可选配置+健康探测；初始态从 ops_settings 恢复
	// （无库部署=内存态，重启回 cloud 默认）。
	ttsClient, ttsLocalProbe, ttsSupplySettings := configuredTTSSupply(cfg)
	defer ttsLocalProbe.Close()
	asrClient := configuredSpeechRecognizer(cfg)
	directorDrafts := directordraft.NewService(asrClient, directordraft.NewLLMExtractor(structured.NewClient(cfg.MiMoBaseURL, cfg.MiMoAPIKey, cfg.MiMoModel)))
	// 用户轮次信号去重器（server-residual-polish 1.3：原包级 global，改为
	// main() 构造后经 watchDeps 显式注入）。
	submittedUserSignals := newSignalDeduper(userSignalDedupeTTL, userSignalDedupeMaxEntries)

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
	outboxCtx, outboxCancel := context.WithCancel(runtimeCtx)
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
	memobaseAdapter := memory.NewMemobase(memory.MemobaseConfig{
		BaseURL:      cfg.MemobaseURL,
		Token:        cfg.MemobaseToken,
		Timeout:      cfg.MemobaseExtractionTimeout(),
		FlushTimeout: cfg.MemobaseFlushTimeout(),
	})
	if cfg.DeletionRegistryDir != "" {
		openRegistry := privacy.OpenRegistry
		if strings.EqualFold(cfg.Environment, "production") {
			openRegistry = privacy.OpenExistingRegistry
		}
		registry, registryErr := openRegistry(cfg.DeletionRegistryDir)
		if registryErr != nil {
			log.Fatalf("deletion registry unavailable: %v", registryErr)
		}
		privacyService.WithRegistry(registry)
		_, err = privacyService.RemoteMemoryRequired(memobaseAdapter.Configured())
		if err != nil {
			log.Fatalf("remote memory deletion provenance: %v", err)
		}
		if err := privacyService.ReconcileRegistry(runtimeCtx); err != nil {
			log.Fatalf("deletion registry reconcile: %v", err)
		}
	}
	if memorySessions, ok := sessionStore.(*auth.MemoryStore); ok {
		memorySessions.WithLifecycleGuard(privacyService.Check)
		privacyService.WithParticipants(privacy.Participant{Name: "sessions", Purge: memorySessions.PurgeUser})
	}
	cleanupCtx, cleanupCancel := context.WithCancel(runtimeCtx)
	defer cleanupCancel()
	background.Go(func() { runPrivacyCleanup(cleanupCtx, privacyService) })
	operatorWrites := operatorwrite.NewMemoryService()
	if cfg.DatabaseURL != "" {
		postgresOperatorWrites, err := operatorwrite.OpenPostgresService(context.Background(), cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("postgres operator idempotency store: %v", err)
		}
		operatorWrites = postgresOperatorWrites
	}
	defer operatorWrites.Close()
	// ADR-0008 operator identity: personal tokens live in the operators table
	// (migration 042) with an in-process store when no database exists.
	// Bootstrap seeds the first director from QIUQIU_BOOTSTRAP_OPERATOR
	// ("name:token") when the table is empty; revocation = row deletion.
	var operatorStore operatorauth.Directory = operatorauth.NewMemoryStore()
	if cfg.DatabaseURL != "" {
		postgresOperators, err := operatorauth.OpenPostgresStore(context.Background(), cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("postgres operator store: %v", err)
		}
		defer postgresOperators.Close()
		operatorStore = postgresOperators
	}
	if err := operatorauth.Bootstrap(context.Background(), operatorStore, os.Getenv("QIUQIU_BOOTSTRAP_OPERATOR"), log.Printf); err != nil {
		log.Printf("operator bootstrap skipped: %v", err)
	}
	seedDemoOperator(context.Background(), operatorStore, cfg.Environment, log.Printf)
	authz := newOperatorAuthz(cfg, operatorStore).withJWTSecret(cfg.JWTSecret)
	hub.WithOperatorAuthenticator(authz.claims)
	// ADR-0010: the JWT secret is required once any password account exists.
	// Startup only warns (legacy token-only deployments are valid); the login
	// route enforces it per request.
	if passwordChecker, ok := operatorStore.(operatorauth.PasswordAccounts); ok {
		if passwordChecker.HasPasswordAccounts(context.Background()) && strings.TrimSpace(cfg.JWTSecret) == "" {
			log.Printf("WARNING: operator password accounts exist but QIUQIU_JWT_SECRET is not set — console login will refuse until it is configured")
		}
	}
	var sportsClient datasource.EventsClient
	if cfg.APISportsAPIKey != "" {
		sportsClient = datasource.NewClient(cfg.APISportsAPIKey).WithBaseURL(cfg.APISportsBaseURL)
	}
	// ESPN 快照源(auto-hosting 2.4):免费无 key,恒装配(健康状态显形,
	// /sources/start 按需启用;非官方无 SLA,api-sports 为备用源)。
	espnClient := datasource.NewEspnClient()
	// 稳定窗自动确认(auto-hosting,ADR-0024):默认 30s,0=禁用。
	autoConfirmWindow := time.Duration(cfg.AutoConfirmWindowSeconds) * time.Second
	sourceManager := datasource.NewManager(context.Background(), matchStore, sportsClient, datasource.ManagerConfig{AutoConfirmWindow: autoConfirmWindow}).WithEspnClient(espnClient)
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
		background.Go(func() { runObservationExpiry(cleanupCtx, observationCoordinator) })
	}
	// 气氛旁路（ambient-audio-observation）：AMBIENT_AED_URL 留空即停用；
	// 事件只作 observation store 的 kind=ambient 旁证（最低权重档），永不作
	// Match Fact（ADR-0002）。sidecar 不可达时旁路静默失败，主链路无感。
	var ambientSidecar *ambientRelay
	if strings.TrimSpace(cfg.AmbientAEDURL) != "" {
		ambientSidecar = newAmbientRelay(
			ambient.NewClient(cfg.AmbientAEDURL).WithTimeout(cfg.AmbientAEDTimeout()),
			observationCoordinator,
		)
	}
	// 轮次检测 sidecar（voice-turn-detection 决策 c）：QIUQIU_TURN_SIDECAR_URL
	// 留空即 model 插槽降级（turn_query 回 isComplete:null，客户端下探静默
	// 档）；sidecar 不可达时同样按 null 兜底，主链路无感。
	turnSidecar := newTurnSidecarClient(cfg.TurnSidecarURL, cfg.TurnSidecarTimeout())
	if cfg.TurnSidecarURL == "" && cfg.MiMoAPIKey != "" {
		fastLLM := llm.NewClient(cfg.MiMoBaseURL, cfg.MiMoAPIKey, cfg.MiMoFastModel)
		turnSidecar.WithSemanticEndpointer(speech.NewSemanticEndpointer(fastLLM))
	}
	// 用户语音情绪旁路（user-voice-affect 波1）：QIUQIU_USER_AFFECT_URL 留空
	// 即旁路整体停用；结论只落语音 trace 观测，永不进比赛事实账本。
	var userAffectSidecar *useraffect.Client
	if strings.TrimSpace(cfg.UserAffectURL) != "" {
		userAffectSidecar = useraffect.NewClient(cfg.UserAffectURL).WithTimeout(cfg.UserAffectTimeout())
	}
	// 意图注册表漂移断言（openspec/changes/intent-registry）：启动即校验
	// 注册表镜像与 router 硬编码事实一致，不一致 fail-fast。
	if err := companion.ValidateIntentRegistry(); err != nil {
		log.Fatalf("intent registry validation: %v", err)
	}
	// 提醒簿（openspec/changes/proactive-scheduler，ADR-0015）：有库走
	// Postgres（migration 045），无库走内存实现（测试/裸跑降级）。
	var reminderStore proactive.Store = proactive.NewMemoryStore()
	reminderRecovery := proactive.NewReminderRecoveryBus()
	if cfg.DatabaseURL != "" {
		postgresReminders, err := proactive.OpenPostgresStore(context.Background(), cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("postgres reminder store: %v", err)
		}
		defer postgresReminders.Close()
		reminderStore = postgresReminders
	}
	// 语义记忆嵌入端点（第二波）：留空 = 停用向量路与知识向量检索。
	var knowledgeEmbedder knowledge.Embedder
	if cfg.EmbeddingBaseURL != "" {
		embKey := cfg.EmbeddingAPIKey
		if embKey == "" {
			embKey = "ollama"
		}
		knowledgeEmbedder = embedding.NewClient(cfg.EmbeddingBaseURL, cfg.EmbeddingModel, embKey)
	}
	// 知识库装配（ADR-0017 修订，knowledge-curation-console）：有库走 DB
	// 存储（repo YAML 降级幂等 seed，运行时读 DB），无库维持 YAML 直读。
	var knowledgeLibrary *knowledge.Library
	var knowledgeStore knowledge.Store
	if cfg.KnowledgeDir != "" {
		library, store, err := knowledge.Open(context.Background(), cfg.KnowledgeDir, cfg.DatabaseURL, knowledgeEmbedder, log.Printf)
		if err != nil {
			log.Fatalf("knowledge library: %v", err)
		}
		defer library.Close()
		// 向量路余弦阈值 config 化(agent-internals A3)。
		library.SetCosThreshold(cfg.KnowledgeCosThreshold)
		knowledgeLibrary, knowledgeStore = library, store
	}
	// 足球百科 RAG 层（2026-12-25 阶段 1）：676 篇足球百科 + 229 实体 + 72h RSS。
	var encyclopediaStore *encyclopedia.Store
	var rssFetcher *encyclopedia.RSSFetcher
	if cfg.DatabaseURL != "" {
		var reranker encyclopedia.Reranker
		if cfg.RerankerAPIKey != "" {
			reranker = encyclopedia.NewSiliconFlowReranker(cfg.RerankerBaseURL, cfg.RerankerModel, cfg.RerankerAPIKey)
		}
		encStore, err := encyclopedia.OpenStore(context.Background(), cfg.DatabaseURL, encyclopedia.StoreOptions{
			Embedder:        knowledgeEmbedder,
			Reranker:        reranker,
			RerankThreshold: cfg.RerankerThreshold,
			EmbedModel:      cfg.EmbeddingModel,
		})
		if err != nil {
			log.Printf("encyclopedia store unavailable (degraded): %v", err)
		} else {
			defer encStore.Close()
			encyclopediaStore = encStore
			var fastSummarizer encyclopedia.TextSummarizer
			if cfg.MiMoAPIKey != "" {
				fastSummarizer = newsFlashSummarizer{client: llm.NewClient(cfg.MiMoBaseURL, cfg.MiMoAPIKey, cfg.MiMoFastModel)}
			}
			rssFetcher = encyclopedia.NewRSSFetcher(encStore, fastSummarizer)
		}
	}
	liveQuerier := datasource.NewLiveFootballQuerier(cfg.FootballDataToken, cfg.TheSportsDBKey)
	webSearchClient := llm.NewWebSearchClient(cfg.MiMoBaseURL, cfg.MiMoAPIKey, cfg.MiMoFastModel, cfg.WebSearchEnabled)
	// 情感记忆（T0-T4 半衰期 + Sleep-time 异步整合）与 84 条足球迷生活池（阶段 3）
	var affectiveStore *memory.AffectiveStore
	var personaPool *pgxpool.Pool
	var lifePoolSvc *relationship.LifePoolService
	if cfg.DatabaseURL != "" {
		if pPool, err := pgxpool.New(context.Background(), cfg.DatabaseURL); err == nil {
			defer pPool.Close()
			personaPool = pPool
			affectiveStore = memory.NewAffectiveStoreFromPool(pPool)
			lifePoolSvc = relationship.NewLifePoolService(pPool)
			_ = lifePoolSvc.SeedDefaults(context.Background())
		}
	} else {
		lifePoolSvc = relationship.NewLifePoolService(nil)
	}
	runtimeCtxProvider := companion.NewRuntimeContextProvider(
		companion.NewPostgresPersonaLoader(personaPool),
		affectiveStore,
		lifePoolSvc,
	)
	// 订阅簿（openspec/changes/season-subscription）：有库走 Postgres
	//（migration 047），无库走内存实现。
	var subscriptionStore proactive.SubscriptionStore = proactive.NewMemorySubscriptionStore()
	if cfg.DatabaseURL != "" {
		postgresSubs, err := proactive.OpenPostgresSubscriptionStore(context.Background(), cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("postgres subscription store: %v", err)
		}
		defer postgresSubs.Close()
		subscriptionStore = postgresSubs
	}
	// 人格互动规范（openspec/changes/character-settings）：三入口一状态。
	var characterSettings *relationship.CharacterSettings
	if cfg.DatabaseURL != "" {
		postgresSettings, err := relationship.OpenPostgresCharacterSettingStore(context.Background(), cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("postgres character settings: %v", err)
		}
		defer postgresSettings.Close()
		characterSettings, err = relationship.NewCharacterSettings(postgresSettings)
		if err != nil {
			log.Fatalf("character settings: %v", err)
		}
	} else {
		characterSettings, _ = relationship.NewCharacterSettings(relationship.NewMemoryCharacterSettingStore())
	}
	companionAgent := companion.NewAgent(companionTools).WithReminders(reminderStore).WithSubscriptions(subscriptionStore).WithKnowledge(knowledgeLibrary)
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
	reflectionLedger, _ := interactionLedger.(interaction.RecoveryLedger)
	// 运营观测实时流（operations-live-stream）：ledger 的旁路观察者——
	// 广播裁剪后的 wire 事件，饱和丢弃只计数，永不反伤落库。
	opsStream := NewOpsStream(256)
	opsCtx, opsCancel := context.WithCancel(runtimeCtx)
	defer opsCancel()
	background.Go(func() { opsStream.Run(opsCtx) })
	interactionLedger = newObservingLedger(interactionLedger, opsStream.Observe)
	companionAgent.WithInteractionLedger(interactionLedger)
	var scheduleReaderSource companion.ScheduleReader
	if reader, ok := sportsClient.(scheduleFixturesClient); ok {
		scheduleReaderSource = apiSportsScheduleReader{client: reader}
		companionAgent.WithScheduleReader(scheduleReaderSource)
	} else if reader, ok := sportsClient.(todayFixturesClient); ok {
		scheduleReaderSource = apiSportsScheduleReader{client: reader}
		companionAgent.WithScheduleReader(scheduleReaderSource)
	}
	// 订阅展开节拍（Q17）：每 12 小时合并扫描未来 14 天，新赛程增量补提醒。
	background.Go(func() { runSubscriptionExpansion(outboxCtx, subscriptionStore, reminderStore, scheduleReaderSource) })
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
	companionAgent.WithDirector(relationship.NewDirector(relationshipRepository))
	relationshipResetter, _ := relationshipRepository.(relationship.MatchResetter)
	observationResetter, _ := observationCoordinator.(observation.MatchResetter)
	demoResetter = demoStateResetter{traces: demoResetter, relationships: relationshipResetter, observations: observationResetter}
	// ADR-0006 memory seam: async observations queue into Memobase with the
	// local audit/backlog tables; without a database the queue still runs and
	// simply degrades to Ledger-only recall. The open-thread ledger (C2), the
	// user talkativeness preference and the portrait override layer (C3
	// 球球懂我) stay local Postgres tables.
	memoryCtx, memoryCancel := context.WithCancel(runtimeCtx)
	defer memoryCancel()
	reflectionOptions := reflectionRecoveryOptions(reflectionLedger, matchStore, privacyService)
	var memoryQueue *memory.Queue
	var memoryPreferenceStore *memory.PostgresRecords
	// EMBEDDING_BASE_URL 留空时不装配瞬间索引；配置后 Observe 异步嵌写，
	// Recall 在画像之外融合内容精确与向量检索。查询 embedding 故障时，
	// 内容精确路仍可检索已入库素材；写入故障时两路都可能没有该素材。
	var vectorOptions []memory.QueueOption
	if cfg.EmbeddingBaseURL != "" && knowledgeEmbedder != nil {
		if cfg.RecallDecayDays > 0 {
			vectorOptions = append(vectorOptions, memory.WithRecallDecay(float64(cfg.RecallDecayDays)))
		}
		if cfg.DatabaseURL != "" {
			vectorStore, err := memory.OpenPostgresVectorStore(context.Background(), cfg.DatabaseURL)
			if err != nil {
				log.Fatalf("postgres vector store: %v", err)
			}
			defer vectorStore.Close()
			vectorOptions = append(vectorOptions, memory.WithVectorRecall(vectorStore, knowledgeEmbedder))
		} else {
			vectorOptions = append(vectorOptions, memory.WithVectorRecall(memory.NewMemoryVectorStore(), knowledgeEmbedder))
		}
	}
	if cfg.DatabaseURL != "" {
		memoryRecords, err := memory.OpenRecords(context.Background(), cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("postgres memory records: %v", err)
		}
		defer memoryRecords.Close()
		memoryThreads, err := memory.OpenThreadStore(context.Background(), cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("postgres memory threads: %v", err)
		}
		defer memoryThreads.Close()
		queueOptions := []memory.QueueOption{memory.WithReflectionStore(memoryRecords), memory.WithUserBarrier(privacyService.WithUser), memory.WithReflections(memoryRecords), memory.WithThreads(memoryThreads), memory.WithPortraitOverlays(memoryRecords), memory.WithCitationStore(memoryRecords)}
		queueOptions = append(queueOptions, reflectionOptions...)
		// 画像冲突操作集（portrait-maintenance 阶段一）：Reflection 把新主
		// 张并入权威层前先经 structured seam 判定 ADD/UPDATE/DELETE/NOOP。
		// 未配判定模型（CI/evals）即盲 ADD——冲突知识集中在操作集一处，是
		// 加深而不是旁路。
		if cfg.MiMoAPIKey != "" {
			structuredClient := structured.NewClient(cfg.MiMoBaseURL, cfg.MiMoAPIKey, cfg.MiMoModel)
			queueOptions = append(queueOptions, memory.WithPortraitOps(memory.NewLLMPortraitOpDecider(structuredClient, shadowSlotsFromConfig(cfg))))
			// 写回 dry-run 审查（memory-scoring 8.3）：与判定器同一 seam，
			// 无 key 环境（CI/evals）缺席=直落（现状）。
			queueOptions = append(queueOptions, memory.WithWritebackReviewer(memory.NewLLMWritebackReviewer(structuredClient)))
		}
		queueOptions = append(queueOptions, memory.WithPortraitDecay(cfg.PortraitDecayDays))
		queueOptions = append(queueOptions, vectorOptions...)
		memoryQueue = memory.NewQueue(memobaseAdapter, memoryRecords, memoryRecords, queueOptions...)
		memoryPreferenceStore = memoryRecords
	} else {
		// No database: the C3 portrait overlay layer lives in-process so the
		// 球球懂我 page still edits real state for the running server. 话题
		// 台账同理挂内存 ThreadStore——缺了它线程候选全静默丢弃，话题台账
		// 永远为空（2026-09-29 演示轮实证）。
		queueOptions := []memory.QueueOption{memory.WithReflectionStore(memory.NewMemoryReflectionStore()), memory.WithUserBarrier(privacyService.WithUser), memory.WithPortraitOverlays(memory.NewMemoryPortraitOverlays()), memory.WithThreads(memory.NewFake())}
		queueOptions = append(queueOptions, reflectionOptions...)
		queueOptions = append(queueOptions, vectorOptions...)
		if cfg.MiMoAPIKey != "" {
			structuredClient := structured.NewClient(cfg.MiMoBaseURL, cfg.MiMoAPIKey, cfg.MiMoModel)
			queueOptions = append(queueOptions, memory.WithPortraitOps(memory.NewLLMPortraitOpDecider(structuredClient, shadowSlotsFromConfig(cfg))))
			// 写回 dry-run 审查（memory-scoring 8.3）：与判定器同一 seam，
			// 无 key 环境（CI/evals）缺席=直落（现状）。
			queueOptions = append(queueOptions, memory.WithWritebackReviewer(memory.NewLLMWritebackReviewer(structuredClient)))
		}
		queueOptions = append(queueOptions, memory.WithPortraitDecay(cfg.PortraitDecayDays))
		memoryQueue = memory.NewQueue(memobaseAdapter, nil, nil, queueOptions...)
	}
	// 球友手记：无库用内存存储；生成器缺席或失败时回确定性底稿，
	// 无公开比赛素材则跳过。生成文案只做非空与比分后校验。
	var journalStore journal.Store
	var journalMoments journal.MomentSource
	var journalService *journalService
	if cfg.DatabaseURL != "" {
		journalPostgres, journalErr := journal.OpenPostgresStore(context.Background(), cfg.DatabaseURL)
		if journalErr != nil {
			log.Fatalf("postgres journal store: %v", journalErr)
		} else {
			journalStore = journalPostgres
			defer journalPostgres.Close()
		}
	} else {
		journalStore = &journal.MemoryStore{}
	}
	var journalTextGenerator journal.TextGenerator
	if llmClient != nil {
		journalTextGenerator = journal.NewLLMGenerator(llmClient)
	}
	journalService = newJournalService(matchStore, memoryQueue, journalStore, journalTextGenerator)
	journalStore = journalService.store
	journalMoments = journalService.moments
	privacyService.WithParticipants(privacy.Participant{Name: "queued_memory", Purge: memoryQueue.DropUserMemory})
	if cfg.DeletionRegistryDir != "" || memobaseAdapter.Configured() {
		privacyService.WithRemoteMemoryPurge(memobaseAdapter.DeleteUser)
	}
	background.Go(func() { privacyService.Run(cleanupCtx) })

	companionAgent.WithMemories(memoryQueue)
	background.Go(func() { memoryQueue.Run(memoryCtx) })
	if affectiveStore != nil {
		background.Go(func() {
			ticker := time.NewTicker(time.Hour)
			defer ticker.Stop()
			for {
				select {
				case <-memoryCtx.Done():
					return
				case <-ticker.C:
					cCtx, cancel := context.WithTimeout(memoryCtx, 30*time.Second)
					_, _ = affectiveStore.RunSleepTimeConsolidation(cCtx, time.Now().UTC())
					cancel()
				}
			}
		})
	}
	var postMatchConsumer func(context.Context, string, string)
	if _, persistent := journalStore.(*journal.PostgresStore); !persistent {
		postMatchConsumer = journalService.afterPostMatch
	}
	background.Go(func() { runReflectionBeat(memoryCtx, memoryQueue, 15*time.Minute, postMatchConsumer) })
	if recoveryStore, ok := journalStore.(*journal.PostgresStore); ok {
		background.Go(func() { runJournalRecovery(memoryCtx, recoveryStore, journalService, privacyService) })
	}
	if rssFetcher != nil && cfg.RSSAutoFetchMinutes > 0 {
		interval := time.Duration(cfg.RSSAutoFetchMinutes) * time.Minute
		background.Go(func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-memoryCtx.Done():
					return
				case <-ticker.C:
					fCtx, cancel := context.WithTimeout(memoryCtx, 45*time.Second)
					if rep, err := rssFetcher.FetchAll(fCtx); err != nil && !errors.Is(err, context.Canceled) {
						log.Printf("rss auto-fetch error: %v", err)
					} else if rep.Inserted > 0 {
						log.Printf("rss auto-fetch: inserted=%d feeds=%d", rep.Inserted, rep.FetchedFeeds)
					}
					cancel()
				}
			}
		})
	}
	if llmClient != nil {
		companionAgent.WithRealizer(
			companion.NewLLMReplyRealizer(llmClient).WithRuntimeContext(runtimeCtxProvider),
			cfg.CompanionRealizerTimeout(),
		)
	}
	if encyclopediaStore != nil {
		companionAgent.WithEncyclopedia(
			encyclopediaStore,
			companion.NewEncyclopediaSynthesizer(llmClient).WithRuntimeContext(runtimeCtxProvider),
		)
	}
	companionAgent.WithRuntimeContext(runtimeCtxProvider)
	companionAgent.WithLiveFootballQuerier(liveQuerier)
	companionAgent.WithWebSearch(webSearchClient)
	// ADR-0009 intent router: keyword-miss turns route through mimo-v2.5 when
	// a key is configured; unset (CI/evals) keeps the legacy behaviour.
	companionAgent.WithRouter(router.NewClient(router.Config{
		BaseURL: cfg.RouterBaseURL,
		APIKey:  cfg.RouterAPIKey,
		Model:   cfg.RouterModel,
		Timeout: time.Duration(cfg.RouterTimeoutMS) * time.Millisecond,
	}))
	if registrar, ok := matchStore.(matchstate.EventObserverRegistrar); ok && observationCoordinator != nil {
		registrar.SetEventObserver(func(event matchstate.MatchEvent) error {
			if event.EventType == "match_end" || event.EventType == "fulltime" {
				memoryQueue.NotifyMatchEnded(event.MatchID)
				scheduleFulltimeReviewReminders(memoryCtx, reminderStore, memoryQueue, matchStore, event)
			}
			observationCtx, observationCancel := context.WithTimeout(cleanupCtx, 5*time.Second)
			defer observationCancel()
			_, err := companionAgent.HandleObservationFactChanged(observationCtx, event, time.Now().UTC())
			return err
		})
	}
	if outboxRunner != nil {
		background.Go(func() { outboxRunner.RunOutbox(outboxCtx) })
	}

	// 提醒簿清理节拍：过期待递翻 suppressed，按赛前/复盘类别转记忆素材
	// 并保留提醒来源及比赛归属。到点投递由连接内
	// 低频检查与连接时补递承担（socket 归连接所有）。
	background.Go(func() {
		proactive.SweepLoop(outboxCtx, reminderStore, func(ctx context.Context, reminder proactive.Reminder) {
			if memoryQueue == nil {
				return
			}
			_ = memoryQueue.Observe(ctx, expiredReminderMoment(reminder))
		}, time.Minute)
	})

	mux := http.NewServeMux()
	// /mcp 只读账本 MCP server（mcp-registry-serve 5.2）：运营台凭证同体系，
	// 匿名 401；装配细节见 mcp_api.go。
	mountMCPServer(mux, cfg, matchStore, scheduleReaderSource, operatorStore)
	watchSessions := conversation.NewWatchSessionRegistry(runtimeCtx, conversation.Config{})
	privacyService.OnDeletion(func(userID string) { hub.CloseUser(userID); watchSessions.ForgetUser(userID) })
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
	requiredChecks := map[string]runtimehealth.Check{}
	if postgresPrivacy, ok := privacyStore.(*privacy.PostgresStore); ok {
		requiredChecks["database"] = postgresPrivacy.Ping
	}
	if cfg.DeletionRegistryDir != "" {
		requiredChecks["deletion_registry"] = func(ctx context.Context) error { return privacyService.RegistryHealth(ctx) }
	}
	optionalChecks := map[string]runtimehealth.Check{}
	if memobaseAdapter.Configured() {
		optionalChecks["remote_memory"] = memobaseAdapter.CheckHealth
	}
	if cfg.TTSLocalURL != "" {
		optionalChecks["local_tts"] = func(context.Context) error {
			if !ttsLocalProbe.Available() {
				return errors.New("local tts unavailable")
			}
			return nil
		}
	}
	probe := runtimehealth.New(requiredChecks, optionalChecks)
	mux.HandleFunc("/health", probe.Live)
	mux.HandleFunc("/ready", probe.Ready)
	// 客户端语音健康遥测账本（快修 P1 观测面）：watch 连接与 console 面板
	// 共享同一实例；进程内环形缓冲，重启清零。
	clientHealthLedger := observation.NewClientHealthLedger()
	mux.HandleFunc("/api/sessions/", handleSessionAPI(sessionManager, cfg))
	mux.HandleFunc("/api/me/", handlePrivacyAPI(sessionManager, cfg, privacyService))
	mux.HandleFunc("/api/me/character", handleCharacterAPI(sessionManager, cfg, characterSettings, interactionLedger))
	// C3 球球懂我: the user-facing portrait page (read/edit/forget) on the
	// privacy API's transport (session bearer auth, account-scoped).
	mux.HandleFunc("/api/me/portrait", handlePortraitAPI(sessionManager, cfg, memoryQueue))
	// 未完话题条(memory-surfacing 1.7)+共同瞬间页(1.4/1.5):用户侧只读面。
	mux.HandleFunc("/api/me/threads", handleThreadsAPI(sessionManager, cfg, memoryQueue))
	mux.HandleFunc("/api/me/moments", handleMomentsAPI(sessionManager, cfg, memoryQueue))
	mux.HandleFunc("/api/me/moments/{momentId}", handleMomentsAPI(sessionManager, cfg, memoryQueue))
	// 球友手记+赛季记忆册（teammate-journal）：阅读面（列表/点赞/可删/成册）。
	mux.HandleFunc("/api/me/journal", handleJournalAPI(sessionManager, cfg, journalStore, journalMoments))
	mux.HandleFunc("/api/me/journal/{entryId}", handleJournalAPI(sessionManager, cfg, journalStore, journalMoments))
	mux.HandleFunc("/api/me/journal/{entryId}/like", handleJournalAPI(sessionManager, cfg, journalStore, journalMoments))
	mux.HandleFunc("/api/me/journal/album", handleJournalAPI(sessionManager, cfg, journalStore, journalMoments))
	mux.HandleFunc("/api/matches/catalog", handleMatchCatalog(matchStore, cfg))
	mux.HandleFunc("/api/matches/", handleMatchAPIWithOperatorAuth(matchStore, traceReader, demoResetter, cfg, llmClient, sourceManager, directorDrafts, interactionLedger, authz, operatorWrites))
	// ADR-0008 operations console API: the three-tier IA data surface
	// (overview → match → user) behind operator auth + scopes.
	mux.HandleFunc("/api/console/", handleConsoleAPI(consoleAPI{
		cfg:              cfg,
		authz:            authz,
		matches:          matchStore,
		traces:           traceReader,
		ledger:           interactionLedger,
		sessions:         watchSessions,
		memories:         memoryQueue,
		reminders:        reminderStore,
		reminderRecovery: reminderRecovery,
		privacy:          privacyService,
		sources:          sourceManager,
		operators:        operatorStore,
		preferences:      memoryPreferenceStore,
		writes:           operatorWrites,
		interruptions:    sharedInterruptions,
		clientHealth:     clientHealthLedger,
		supply:           ttsClient,
		localProbe:       ttsLocalProbe,
		supplySettings:   ttsSupplySettings,
		jwtSecret:        cfg.JWTSecret,
	}))
	// 知识策展面（knowledge-curation-console）：/api/console/knowledge 子树，
	// ServeMux 最长前缀优先、独立路由表，不动 console 既有注册表。
	knowledgeAPIHandler := handleKnowledgeAPI(knowledgeAPI{
		cfg: cfg, authz: authz, library: knowledgeLibrary, store: knowledgeStore,
		writes: operatorWrites, operators: operatorStore,
	})
	mux.Handle("/api/console/knowledge", knowledgeAPIHandler)
	mux.Handle("/api/console/knowledge/", knowledgeAPIHandler)
	encyclopediaAPIHandler := handleEncyclopediaAPI(encyclopediaAPI{
		cfg: cfg, authz: authz, store: encyclopediaStore,
		embedder: knowledgeEmbedder, rssFetcher: rssFetcher, webSearch: webSearchClient,
		writes: operatorWrites, operators: operatorStore,
		matches: matchStore, traces: traceReader, ledger: interactionLedger,
	})
	mux.Handle("/api/console/encyclopedia/", encyclopediaAPIHandler)
	mux.Handle("/api/console/evals/", encyclopediaAPIHandler)
	personaAPIHandler := handlePersonaAPI(personaAPI{
		cfg: cfg, authz: authz, pool: personaPool, affectiveStore: affectiveStore,
		writes: operatorWrites, operators: operatorStore,
		onPersonaChanged: runtimeCtxProvider.InvalidatePersonaCache,
	})
	mux.Handle("/api/console/persona/", personaAPIHandler)
	mux.Handle("/api/console/memory/consolidate", personaAPIHandler)
	// Grafana 同源反代（operations-metrics-stack）：QIUQIU_GRAFANA_URL 配
	// 置时 /grafana/* → Grafana，console 观测页 iframe 走同源（可注 CSS
	// 隐藏 controls chrome）。
	if grafanaUpstream := strings.TrimSpace(os.Getenv("QIUQIU_GRAFANA_URL")); grafanaUpstream != "" {
		mux.Handle("/grafana/", grafanaProxyHandler(grafanaUpstream))
	}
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
	// operator.html 已退役（ADR-0013）：实时运营面收敛到 /console 新导播台，
	// 旧页与其服务端点一并删除；/api/matches/* 冻结形状由迁移后的 28 条
	// operator-control evals 继续守护。
	registerDevelopmentPages(mux, cfg.Environment, "../client/assets/live2d")
	webApp := http.FileServer(http.Dir(resolveWebAppDir()))
	// ADR-0008 operations console (built from ../console/dist), hash-routed
	// SPA: /console/ serves index.html, /console redirects to keep the slash.
	registerConsolePages(mux, resolveConsoleDir())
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
	// /ws/match/ 实时会话引擎（原 675 行内联闭包，见 watchconnection.go）。
	mux.HandleFunc("/ws/match/", handleWatchConnection(watchDeps{
		hub: hub, matchStore: matchStore, traceReader: traceReader, watchSessions: watchSessions,
		agent: companionAgent, tts: ttsClient, asr: asrClient, cfg: cfg, memories: memoryQueue,
		reminders:        reminderStore,
		reminderRecovery: reminderRecovery,
		submittedSignals: submittedUserSignals,
		ambient:          ambientSidecar,
		turnSidecar:      turnSidecar,
		userAffect:       userAffectSidecar,
		clientHealth:     clientHealthLedger,
		sessions:         sessionManager,
		privacy:          privacyService,
	}))
	// /ws/ops 运营观测流（operations-live-stream）：复用鉴权链升级 + 运营
	// 面放行；订阅者只收裁剪后的 wire 事件（无正文）。
	mux.HandleFunc("/ws/ops", handleOpsStream(hub, opsStream))

	addr := ":" + cfg.Port
	log.Printf("qiuqiu server starting on %s", addr)
	server := newHTTPServer(addr, mux)
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-runtimeCtx.Done()
		probe.Drain()
		hub.CloseAll()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("server shutdown: %v", err)
		}
	}()
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Printf("server: %v", err)
	}
	runtimeCancel()
	<-shutdownDone
	sourceManager.Close()
	background.Wait()
	memoryQueue.WaitForVectorWrites()
}

// shadowSlotsFromConfig 把 config 里的可遮蔽合成槽清单（"topic/subTopic" CSV）
// 解析成判定器候选；空段跳过——遮蔽是尽力而为的收口，解析失败不致命。
func shadowSlotsFromConfig(cfg *config.Config) []memory.PortraitSlotRef {
	slots := make([]memory.PortraitSlotRef, 0, len(cfg.PortraitShadowSlots))
	for _, raw := range cfg.PortraitShadowSlots {
		parts := strings.SplitN(raw, "/", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			continue
		}
		slots = append(slots, memory.PortraitSlotRef{Topic: strings.TrimSpace(parts[0]), SubTopic: strings.TrimSpace(parts[1])})
	}
	return slots
}

func configuredSpeechRecognizer(cfg *config.Config) *asr.Client {
	if cfg == nil {
		return asr.NewClient("")
	}
	return asr.NewClient(cfg.MiMoAPIKey).WithBaseURL(cfg.MiMoBaseURL).WithModel("mimo-v2.5-asr")
}

func configuredSpeechSynthesizer(cfg *config.Config) speechSynthesizer {
	if cfg == nil {
		return nil
	}
	if cfg.BreezeAPIKey != "" {
		return tts.NewBreezeClient(cfg.BreezeAPIKey).
			WithBaseURL(cfg.BreezeBaseURL).
			WithModel(cfg.BreezeTTSModel).
			WithVoice(cfg.BreezeTTSVoice).
			WithGain(cfg.BreezeTTSGain)
	}
	if cfg.MiMoAPIKey != "" {
		return tts.NewClient(cfg.MiMoAPIKey).WithBaseURL(cfg.MiMoBaseURL).WithModel("mimo-v2.5-tts").WithVoice(cfg.MiMoVoice)
	}
	if strings.EqualFold(cfg.Environment, "development") && strings.TrimSpace(os.Getenv("QIUQIU_RUNTIME_TTS")) == "1" {
		return tts.NewMockClient(runtimeTTSAudio())
	}
	return nil
}

func runtimeTTSAudio() []byte {
	return asr.PCM16ToWAV(make([]byte, 64000))
}

// configuredTTSSupply 装配语音供给开关（tts-supply-switch）：
// 云端支持主备手动切换（BreezeBlue 小知主力 + MiMo 备选），绝不单句中途混声；
// 本地腿按 QIUQIU_TTS_LOCAL_URL 可选配置并起健康探测循环；初始三态从持久层恢复。
func configuredTTSSupply(cfg *config.Config) (*tts.SupplySwitch, *tts.LocalProbe, ttssupply.Store) {
	cloud := configuredSpeechSynthesizer(cfg)
	var local *tts.LocalClient
	if cfg != nil && strings.TrimSpace(cfg.TTSLocalURL) != "" {
		local = tts.NewLocalClient(cfg.TTSLocalURL)
		local = local.WithModel(cfg.TTSLocalModel).WithVoice(cfg.TTSLocalVoice)
	}
	supply := tts.NewSupplySwitch(cloud, local)
	if cfg != nil {
		if cfg.BreezeAPIKey != "" {
			if bc, ok := cloud.(*tts.BreezeClient); ok {
				supply.WithCloudProvider("breeze", bc)
			} else {
				supply.WithCloudProvider("breeze", tts.NewBreezeClient(cfg.BreezeAPIKey).
					WithBaseURL(cfg.BreezeBaseURL).
					WithModel(cfg.BreezeTTSModel).
					WithVoice(cfg.BreezeTTSVoice).
					WithGain(cfg.BreezeTTSGain))
			}
		}
		if cfg.MiMoAPIKey != "" {
			if mc, ok := cloud.(*tts.Client); ok {
				supply.WithCloudProvider("mimo", mc)
			} else {
				supply.WithCloudProvider("mimo", tts.NewClient(cfg.MiMoAPIKey).
					WithBaseURL(cfg.MiMoBaseURL).
					WithModel("mimo-v2.5-tts").
					WithVoice(cfg.MiMoVoice))
			}
		}
	}
	probeInterval := tts.DefaultProbeInterval
	if cfg != nil && cfg.TTSLocalProbeSeconds > 0 {
		probeInterval = time.Duration(cfg.TTSLocalProbeSeconds) * time.Second
	}
	probe := tts.NewLocalProbe(local, probeInterval, 0)
	// 态 b「保持并告警」的告警面（spec：运行中翻转主动可见）：健康翻转
	// 落结构化日志一行——观测惯例与 relay/ambient 同族，Grafana 告警面
	// 可按此日志键接线。
	probe.OnStateChange(func(available bool, reason string) {
		if !available {
			log.Printf("tts supply: local engine unavailable: %s", reason)
			return
		}
		log.Printf("tts supply: local engine healthy")
	})
	probe.Start()

	var settings ttssupply.Store = ttssupply.NewMemoryStore()
	if cfg != nil && strings.TrimSpace(cfg.DatabaseURL) != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		postgresSettings, err := ttssupply.OpenPostgresStore(ctx, cfg.DatabaseURL)
		cancel()
		if err != nil {
			log.Printf("tts supply settings: postgres store unavailable (%v), falling back to memory", err)
		} else {
			settings = postgresSettings
		}
	}
	loadCtx, loadCancel := context.WithTimeout(context.Background(), 3*time.Second)
	initialMode, loadErr := settings.Load(loadCtx)
	loadCancel()
	if loadErr != nil {
		log.Printf("tts supply settings: load failed (%v), keeping cloud default", loadErr)
	} else {
		supply.SetMode(initialMode)
	}
	return supply, probe, settings
}

func observationFollowUpsForUser(responses []companion.ObservationResponse, userID string, now time.Time) []companion.ObservationResponse {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil
	}
	selected := make([]companion.ObservationResponse, 0, len(responses))
	for _, response := range responses {
		if response.Resolution.UserID != userID {
			continue
		}
		if !response.Resolution.FollowUpDeadline.IsZero() && now.After(response.Resolution.FollowUpDeadline) {
			continue
		}
		selected = append(selected, response)
	}
	return selected
}

func registerDevelopmentPages(mux *http.ServeMux, environment, assetsDir string) {
	if strings.EqualFold(strings.TrimSpace(environment), "production") {
		return
	}
	for _, name := range []string{"test-expressions.html", "director-prototype.html"} {
		path := "/" + name
		file := filepath.Join(assetsDir, name)
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			noCache(w)
			http.ServeFile(w, r, file)
		})
	}
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}
}

func runPrivacyCleanup(ctx context.Context, service *privacy.Service) {
	cleanup := func() {
		cleanupCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := service.CleanupExpired(cleanupCtx); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("privacy cleanup error: %v", err)
		}
	}
	cleanup()
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cleanup()
		}
	}
}

func runObservationExpiry(ctx context.Context, coordinator observation.Coordinator) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if _, err := coordinator.Expire(ctx, now.UTC()); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("observation expiry error: %v", err)
			}
		}
	}
}

// 旧装配保留的兜底轮数；现役任务资格由 memory 的反思存储决定。
const reflectFallbackRounds = 5

// runReflectionBeat 启动即扫描，此后每 2 分钟恢复并执行符合资格的反思。
// 15 分钟 idle 资格、重要性累计阈值及每 5 个 idle 轮的兜底由反思存储管理，
// 不承诺固定 75 分钟完成：扫描、租约与重试会影响实际执行时间。
// 同拍清理过期话题，expired 与 addressed 分开记录；反思不改写当前回复。
func runReflectionBeat(ctx context.Context, memoryQueue *memory.Queue, idleInterval time.Duration, afterPostMatch func(context.Context, string, string)) {
	if memoryQueue == nil {
		return
	}
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()
	for {
		beatCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		results, err := memoryQueue.ReflectionBeat(beatCtx, time.Now().UTC())
		cancel()
		if err != nil && !errors.Is(err, memory.ErrUnavailable) && ctx.Err() == nil {
			log.Printf("reflection recovery: %v", err)
		}
		for _, result := range results {
			if result.Trigger == "post_match" && afterPostMatch != nil {
				journalCtx, journalCancel := context.WithTimeout(ctx, 30*time.Second)
				afterPostMatch(journalCtx, result.UserID, result.MatchID)
				journalCancel()
			}
		}
		expireCtx, expireCancel := context.WithTimeout(ctx, 5*time.Second)
		_, _ = memoryQueue.ExpireStaleThreads(expireCtx, time.Now().UTC(), memory.DefaultThreadTTL)
		expireCancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// matchFactRetractedMessage lets a client remove a proactive reply that was
// generated from a fact which is no longer part of the public match record.
func matchFactRetractedMessage(event matchstate.MatchEvent) map[string]interface{} {
	return map[string]interface{}{
		"type": "match_fact_retracted",
		"data": map[string]string{
			"eventId": event.ID,
			"factId":  event.FactID,
		},
	}
}

func clientSnapshot(snapshot matchstate.Snapshot) matchstate.Snapshot {
	snapshot.Integrity = matchstate.MatchIntegrity{}
	return snapshot
}

func operatorAuditEvents(events, publicEvents []matchstate.MatchEvent) []matchstate.MatchEvent {
	effectiveByID := make(map[string]matchstate.Score, len(publicEvents))
	for _, event := range publicEvents {
		effectiveByID[event.ID] = event.Score
	}
	for index := range events {
		events[index].ReportedScore = nil
		events[index].EffectiveScoreAfter = nil
		reported := new(matchstate.Score)
		*reported = events[index].Score
		events[index].ReportedScore = reported
		if effective, exists := effectiveByID[events[index].ID]; exists {
			effectiveAfter := new(matchstate.Score)
			*effectiveAfter = effective
			events[index].EffectiveScoreAfter = effectiveAfter
		}
	}
	return events
}

func handleTranscribedVoiceSessionWithSignalIDOptions(ctx context.Context, agent *companion.Agent, synthesizer speechSynthesizer, matchID, userID, text, provider string, now time.Time, signalID string, options voiceSessionOptions) (voiceSessionResult, error) {
	text = strings.TrimSpace(text)
	voiceMeta := &companion.VoiceTraceMetadata{
		ASRStatus:   "ok",
		ASRText:     text,
		ASRProvider: strings.TrimSpace(provider),
	}
	return completeVoiceSessionWithOptions(
		ctx,
		agent,
		synthesizer,
		matchID,
		userID,
		now,
		signalID,
		voiceSessionResult{Text: text},
		voiceMeta,
		options,
	)
}

type voiceSessionOptions struct {
	ProgressiveSchedule bool
	Timezone            string
	FactRefresh         string
	Talkativeness       string
	// Settings 是用户显式设置的粘性覆盖（settings-in-policy，ADR-0018）。
	Settings *relationship.PreferenceOverrides
	// UserAffect 是用户语音情绪偏置载荷（policy-bits C2）：nil = 开关关/
	// 信号缺席，policy 行为与现状逐字节一致。
	UserAffect *relationship.UserAffectBias
}

func completeVoiceSession(ctx context.Context, agent *companion.Agent, synthesizer speechSynthesizer, matchID, userID string, now time.Time, signalID string, result voiceSessionResult, voiceMeta *companion.VoiceTraceMetadata) (voiceSessionResult, error) {
	return completeVoiceSessionWithOptions(ctx, agent, synthesizer, matchID, userID, now, signalID, result, voiceMeta, voiceSessionOptions{})
}

func completeVoiceSessionWithOptions(ctx context.Context, agent *companion.Agent, synthesizer speechSynthesizer, matchID, userID string, now time.Time, signalID string, result voiceSessionResult, voiceMeta *companion.VoiceTraceMetadata, options voiceSessionOptions) (voiceSessionResult, error) {
	if result.Text == "" {
		if result.ASRError == "" {
			result.ASRError = "empty voice input"
		}
		return result, fmt.Errorf("no usable user text")
	}
	response, err := agent.HandleMessage(ctx, companion.MessageRequest{
		SignalID:            signalID,
		FactRefresh:         options.FactRefresh,
		MatchID:             matchID,
		UserID:              userID,
		Text:                result.Text,
		Timezone:            strings.TrimSpace(options.Timezone),
		Talkativeness:       options.Talkativeness,
		Settings:            options.Settings,
		UserAffect:          options.UserAffect,
		ProgressiveSchedule: options.ProgressiveSchedule,
		Now:                 now,
		Voice:               nonEmptyVoiceMeta(voiceMeta),
	})
	if err != nil {
		return result, err
	}
	result.Reply = response.Reply
	result.Trace = response.Trace
	result.Presentation = response.Presentation
	result.ScheduleLookup = response.ScheduleLookup
	if synthesizer != nil && strings.TrimSpace(result.Reply) != "" {
		// 合成/记账统一走投递服务（voice-streaming-delivery 3.1 双装配线
		// 合一）：收集型 sink 原地接住音频帧供 HTTP 响应返回；WS 路径传
		// nil synthesizer，投递在连接的投递服务内进行。tracker 为请求内
		// 内存实例——操作台语音会话是一次性回合，无跨推送去重需求。
		sink := &collectingResponseSink{}
		service := collectingDeliveryService(agent, synthesizer, sink)
		deliveryResult, err := service.Deliver(ctx, conversation.ResponseDeliveryRequest{
			Reply:        result.Reply,
			Trace:        result.Trace,
			Presentation: result.Presentation,
			Source:       "conversation",
			DeliveryKey:  deliverykey.ForTrace(result.Trace.ID),
		}, nil)
		if err != nil {
			return result, err
		}
		if deliveryResult.AudioDelivered {
			audio := sink.Audio()
			result.AudioData = audio.Data
			result.AudioMIME = audio.MIME
			result.Trace.Voice = ensureVoiceMeta(result.Trace.Voice)
			result.Trace.Voice.TTSStatus = "ok"
			result.Trace.Voice.TTSMime = result.AudioMIME
			result.Trace.Voice.TTSByteCount = len(result.AudioData)
			// 延迟分解：tts_synthesized（voice-transport-upgrade 1.1）。
			// 语义保持累计毫秒（speech_received 基准 = now = 语音会话到达），
			// 与既有 HTTP 路径口径一致（operations-turn-replay）。
			ttsElapsed := time.Since(now).Milliseconds()
			log.Printf("voice latency event: user=%q match=%q signal=%q stage=%q elapsed_ms=%d",
				userID, matchID, signalID, "tts_synthesized", ttsElapsed)
			result.Trace.Voice.LatencyStages = map[string]int{
				"speech_received": 0,
				"tts_synthesized": int(ttsElapsed),
			}
		} else if reason := deliveryResult.FallbackReason; reason != "" {
			result.TTSError = reason
			result.Trace.Voice = ensureVoiceMeta(result.Trace.Voice)
			result.Trace.Voice.TTSStatus = "failed"
			result.Trace.Voice.TTSError = result.TTSError
		}
	}
	return result, nil
}

func handleVoiceTurnWithFactRefresh(snapshot func() matchstate.Snapshot, generate func(text, audio, factRefresh string) (voiceSessionResult, error), suppressFollowUp func(string) bool, text, audio string) (voiceSessionResult, error) {
	before := latestCriticalFactRevisionKey(snapshot())
	result, err := generate(text, audio, "")
	if err != nil {
		return result, err
	}
	after := latestCriticalFactRevisionKey(snapshot())
	if before == after || result.Text == "" {
		return result, nil
	}
	refreshed, refreshErr := generate(result.Text, "", after)
	if refreshErr != nil {
		return result, nil
	}
	if result.Trace.Observation != nil {
		if suppressFollowUp == nil || !suppressFollowUp(result.Trace.Observation.ID) {
			return result, nil
		}
		refreshed.Trace.Observation = result.Trace.Observation
		refreshed.Trace.ToolCalls = append(refreshed.Trace.ToolCalls, companion.ToolCall{
			Name: "observation.follow_up",
			Args: map[string]string{"status": "suppressed_in_band", "observationId": result.Trace.Observation.ID},
		})
	}
	return refreshed, nil
}

func latestCriticalFactRevisionKey(snapshot matchstate.Snapshot) string {
	for _, event := range snapshot.KeyEvents {
		if proactiveUrgency(event.EventType) != conversation.UrgencyCritical {
			continue
		}
		if event.ID != "" {
			return deliverykey.ForEvent(event)
		}
		return fmt.Sprintf("%s:%s:%s:%d:%s", event.EventType, event.Clock, event.UpdatedAt, event.FactRevision, event.FactStatus)
	}
	return ""
}

func replyContextActive(ctx context.Context) bool {
	return ctx != nil && ctx.Err() == nil
}

func proactiveUrgency(eventType string) conversation.Urgency {
	switch eventType {
	case "goal", "red_card", "penalty", "penalty_awarded", "var_check", "var_result", "goal_cancelled", "halftime", "fulltime", "match_end":
		return conversation.UrgencyCritical
	default:
		return conversation.UrgencyNormal
	}
}

func proactiveTTL(eventType string) time.Duration {
	if proactiveUrgency(eventType) == conversation.UrgencyCritical {
		return 45 * time.Second
	}
	return 12 * time.Second
}

func proactiveSchedule(decision relationship.Decision, eventType string) (conversation.Urgency, time.Duration) {
	urgency := proactiveUrgency(eventType)
	ttl := proactiveTTL(eventType)
	if decision.Speech == nil {
		return urgency, ttl
	}
	if decision.Speech.Delivery.Urgency == "critical" {
		urgency = conversation.UrgencyCritical
	} else if decision.Speech.Delivery.Urgency == "normal" {
		urgency = conversation.UrgencyNormal
	}
	if decision.Speech.Delivery.TTLSeconds > 0 {
		ttl = time.Duration(decision.Speech.Delivery.TTLSeconds) * time.Second
	}
	return urgency, ttl
}

func recordPlaybackStatus(ctx context.Context, reader companion.TraceReader, agent *companion.Agent, matchID, traceID, userID, status string) error {
	trace, err := reader.GetTrace(ctx, matchID, traceID)
	if err != nil {
		return err
	}
	if userID == "" || trace.UserID != userID {
		return fmt.Errorf("playback trace owner mismatch")
	}
	return agent.RecordMediaDelivery(ctx, interaction.Event{
		ID:   "playback:" + userID + ":" + matchID + ":" + traceID + ":" + status,
		Kind: interaction.KindPlaybackResult, UserID: userID, MatchID: matchID,
		SignalID: "delivery:" + traceID + ":" + status, TraceID: traceID, DeliveryKey: traceID, PlaybackState: status,
		Source: "client_playback", CreatedAt: time.Now().UTC(),
	})
}

func recordDisplayedReply(ctx context.Context, reader companion.TraceReader, agent *companion.Agent, matchID, traceID, userID string, now time.Time) error {
	trace, err := reader.GetTrace(ctx, matchID, traceID)
	if err != nil {
		return err
	}
	if userID == "" || trace.UserID != userID {
		return fmt.Errorf("displayed reply owner mismatch")
	}
	purpose := "user_reply"
	if trace.Input == "first_meeting" {
		purpose = "first_meeting"
	} else if trace.ObservationResolution != nil {
		purpose = "observation_resolution"
	} else if trace.Reason == companion.ReasonOperatorEventProactive || trace.Reason == companion.ReasonRelationshipMatchReaction {
		purpose = "match_reaction"
	}
	decisionID := ""
	var usedMemoryIDs []string
	if trace.RelationshipDecision != nil {
		decisionID = trace.RelationshipDecision.ID
		usedMemoryIDs = trace.RelationshipDecision.UsedMemoryIDs
	}
	_, err = agent.Plan(ctx, companion.TurnInput{Kind: companion.TurnKindDelivery, Delivery: &companion.DeliveryInput{
		SignalID: "delivery:" + traceID + ":text", TraceID: traceID, UserID: userID, MatchID: matchID,
		DecisionID: decisionID, State: "text_delivered", Purpose: purpose,
		UsedMemoryIDs: usedMemoryIDs, Now: now,
	}})
	if err != nil {
		return err
	}
	if trace.ObservationResolution != nil {
		return agent.MarkObservationResolutionDelivered(ctx, trace.ObservationResolution.DeliveryKey, now)
	}
	return nil
}

func ensureVoiceMeta(meta *companion.VoiceTraceMetadata) *companion.VoiceTraceMetadata {
	if meta != nil {
		return meta
	}
	return &companion.VoiceTraceMetadata{}
}

func nonEmptyVoiceMeta(meta *companion.VoiceTraceMetadata) *companion.VoiceTraceMetadata {
	if meta == nil {
		return nil
	}
	if meta.ASRStatus == "" && meta.ASRText == "" && meta.ASRError == "" && meta.TTSStatus == "" && meta.TTSError == "" {
		return nil
	}
	return meta
}

func applyCORS(w http.ResponseWriter, r *http.Request, cfg *config.Config) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" {
		if !cfg.OriginAllowedForHost(origin, r.Host) {
			http.Error(w, "origin not allowed", http.StatusForbidden)
			return false
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
	}
	w.Header().Set("Access-Control-Allow-Methods", "DELETE, GET, OPTIONS, PATCH, POST")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Idempotency-Key")
	return true
}

func isDemoMatchID(matchID string) bool {
	matchID = strings.TrimSpace(matchID)
	return matchID == "test" || matchID == "operator-config-e2e" || strings.HasPrefix(matchID, "demo-")
}

func writeJSON(w http.ResponseWriter, status int, payload interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("writeJSON error: %v", err)
	}
}

func noCache(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
}

func resolveWebAppDir() string {
	candidates := []string{
		strings.TrimSpace(os.Getenv("QIUQIU_WEB_DIR")),
		"../client/build/web",
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if info, err := os.Stat(filepath.Join(candidate, "index.html")); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return "../client/build/web"
}

// resolveConsoleDir locates the built operations console (ADR-0008): the
// Vite build output at ../console/dist, overridable via QIUQIU_CONSOLE_DIR.
func resolveConsoleDir() string {
	candidates := []string{
		strings.TrimSpace(os.Getenv("QIUQIU_CONSOLE_DIR")),
		"../console/dist",
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if info, err := os.Stat(filepath.Join(candidate, "index.html")); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return "../console/dist"
}

func playbackTraceStatus(state string) string {
	switch state {
	case "started", "ended":
		return "ok"
	case "skipped":
		return "skipped"
	case "blocked":
		return "blocked:autoplay"
	case "interrupted":
		return "interrupted"
	default:
		return "failed:" + state
	}
}

func deliveryStateForPlayback(state string) conversation.DeliveryState {
	switch state {
	case "started":
		return conversation.DeliveryAudioStarted
	case "ended", "completed":
		return conversation.DeliveryCompleted
	case "interrupted":
		return conversation.DeliveryInterrupted
	case "skipped", "blocked":
		return conversation.DeliverySkipped
	default:
		return conversation.DeliveryFailed
	}
}

func terminalPlaybackState(state string) bool {
	switch state {
	case "ended", "completed", "interrupted", "skipped", "blocked":
		return true
	default:
		return false
	}
}

func newTextLLMClient(cfg *config.Config) *llm.Client {
	if cfg == nil || strings.TrimSpace(cfg.MiMoAPIKey) == "" {
		return nil
	}
	return llm.NewClient(cfg.MiMoBaseURL, cfg.MiMoAPIKey, cfg.MiMoModel)
}

func eventFromVoiceDraft(result directordraft.Result, currentScore matchstate.Score) (matchstate.MatchEvent, error) {
	if !result.Ready {
		return matchstate.MatchEvent{}, errors.New("语音内容无法确认完整赛事事件，请补充球队、球员或行为后重试")
	}
	draft := result.Draft
	event := matchstate.MatchEvent{
		Source:            "operator_voice",
		ProviderName:      "director-voice",
		EventType:         draft.EventType,
		Period:            draft.OccurredPeriod,
		Clock:             fmt.Sprintf("%02d:%02d", draft.OccurredSeconds/60, draft.OccurredSeconds%60),
		TeamID:            draft.TeamID,
		TeamName:          draft.TeamName,
		Score:             currentScore,
		Intensity:         3,
		Confirmed:         true,
		FactStatus:        matchstate.FactStatusConfirmed,
		Description:       draft.Description,
		RecommendedAction: recommendedActionForVoiceEvent(draft.EventType),
		Tags:              []string{fmt.Sprintf("clockVersion=%d", draft.CapturedClockVersion), "input=operator_voice"},
	}
	for _, participant := range draft.Participants {
		event.Participants = append(event.Participants, matchstate.Participant{
			Role: participant.Role, Name: participant.Name, TeamID: participant.TeamID, TeamName: participant.TeamName,
		})
	}
	primaryRole := primaryRoleForVoiceEvent(draft.EventType)
	for _, participant := range event.Participants {
		if participant.Role == primaryRole {
			event.PlayerName = participant.Name
			break
		}
	}
	if event.EventType == "goal" {
		switch event.TeamID {
		case "home":
			event.Score.Home++
		case "away":
			event.Score.Away++
		default:
			return matchstate.MatchEvent{}, errors.New("进球事件缺少进球队伍")
		}
	}
	return event, nil
}

func primaryRoleForVoiceEvent(eventType string) string {
	switch eventType {
	case "goal":
		return "scorer"
	case "shot", "miss":
		return "shooter"
	case "save":
		return "keeper"
	case "foul", "yellow_card", "red_card":
		return "offender"
	case "substitution":
		return "sub_on"
	case "injury":
		return "injured"
	default:
		return ""
	}
}

func recommendedActionForVoiceEvent(eventType string) string {
	switch eventType {
	case "goal":
		return "celebrate"
	case "shot", "pressure":
		return "focus"
	case "save":
		return "surprise"
	case "miss":
		return "miss"
	case "foul", "yellow_card":
		return "complain"
	case "red_card":
		return "angry"
	case "injury":
		return "comfort"
	default:
		return "analysis"
	}
}

func markProactiveMode(event *matchstate.MatchEvent) {
	event.Tags = removeTagPrefix(event.Tags, "proactive=")
	if event.EventType == "score_correction" {
		event.ProactiveText = ""
		event.Tags = append(event.Tags, "proactive=quiet")
		return
	}
	if event.ProactiveText == "__quiet__" {
		event.ProactiveText = ""
		event.Tags = append(event.Tags, "proactive=quiet")
		return
	}
	if strings.TrimSpace(event.ProactiveText) == "" {
		event.ProactiveText = companion.FallbackProactiveText(*event)
		event.Tags = append(event.Tags, "proactive=auto")
		return
	}
	event.Tags = append(event.Tags, "proactive=manual")
}

func applyRequestedFactStatus(event *matchstate.MatchEvent) {
	if event == nil || event.FactStatus != "" {
		return
	}
	if event.Confirmed {
		event.FactStatus = matchstate.FactStatusConfirmed
	}
}

func removeTagPrefix(tags []string, prefix string) []string {
	filtered := make([]string, 0, len(tags))
	for _, tag := range tags {
		if strings.HasPrefix(tag, prefix) {
			continue
		}
		filtered = append(filtered, tag)
	}
	return filtered
}

func hasEventTag(event matchstate.MatchEvent, tag string) bool {
	for _, candidate := range event.Tags {
		if candidate == tag {
			return true
		}
	}
	return false
}

func str(m map[string]interface{}, key string) string {
	v, _ := m[key].(string)
	return v
}

func fallbackString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func sendJSON(conn *websocket.Conn, msg interface{}) {
	data, err := json.Marshal(msg)
	if err != nil {
		log.Printf("sendJSON marshal error: %v", err)
		return
	}
	conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
		log.Printf("sendJSON write error: %v", err)
	}
}

type wsWriter struct {
	mu   sync.Mutex
	conn *websocket.Conn
}

func (w *wsWriter) SendJSON(msg interface{}) error {
	return w.SendJSONContext(context.Background(), msg)
}

func (w *wsWriter) SendBinary(data []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := w.conn.WriteMessage(websocket.BinaryMessage, data); err != nil {
		log.Printf("ws binary write error: %v", err)
	}
}

func (w *wsWriter) SendAudio(meta interface{}, data []byte) error {
	return w.SendAudioContext(context.Background(), meta, data)
}

func (w *wsWriter) Ping() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return w.conn.WriteMessage(websocket.PingMessage, nil)
}

// pcmToWav wraps raw PCM 16bit 16kHz mono in a WAV header.
func pcmToWav(pcm []byte) []byte {
	return asr.PCM16ToWAV(pcm)
}
