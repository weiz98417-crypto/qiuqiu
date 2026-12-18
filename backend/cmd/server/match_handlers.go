package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"qiuqiu/internal/asr"
	"qiuqiu/internal/companion"
	"qiuqiu/internal/config"
	"qiuqiu/internal/datasource"
	"qiuqiu/internal/directordraft"
	"qiuqiu/internal/evals"
	"qiuqiu/internal/interaction"
	"qiuqiu/internal/llm"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/observation"
	"qiuqiu/internal/operatorwrite"
	"qiuqiu/internal/relationship"
	"sort"
	"strconv"
	"strings"
	"time"
)

func handleMatchAPI(store matchstate.Repository, traceReader companion.TraceReader, demoResetter companion.DemoResetter, cfg *config.Config, llmClient *llm.Client) http.HandlerFunc {
	return handleMatchAPIWithSources(store, traceReader, demoResetter, cfg, llmClient, nil)
}

func handleMatchCatalog(store matchstate.Repository, cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !applyCORS(w, r, cfg) {
			return
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		catalog, ok := store.(matchstate.CatalogRepository)
		if !ok {
			writeJSON(w, http.StatusOK, map[string]any{"matches": []matchstate.MatchSummary{}})
			return
		}
		matches, err := catalog.PublicMatchCatalog()
		if err != nil {
			http.Error(w, "比赛列表暂时不可用", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"matches": matches})
	}
}

func handleMatchAPIWithSources(store matchstate.Repository, traceReader companion.TraceReader, demoResetter companion.DemoResetter, cfg *config.Config, llmClient *llm.Client, sources *datasource.Manager, writeServices ...*operatorwrite.Service) http.HandlerFunc {
	return handleMatchAPIWithDirectorDraft(store, traceReader, demoResetter, cfg, llmClient, sources, nil, writeServices...)
}

func validateNewMatchConfig(config matchstate.MatchConfig) error {
	if strings.TrimSpace(config.HomeTeam) == "" || strings.TrimSpace(config.AwayTeam) == "" {
		return errors.New("新比赛必须填写主队和客队名称")
	}
	homeStarters := countStartingPlayers(config.HomePlayers)
	awayStarters := countStartingPlayers(config.AwayPlayers)
	if homeStarters < 11 || awayStarters < 11 {
		return fmt.Errorf("新比赛双方至少需要 11 名首发，当前主队 %d 名、客队 %d 名", homeStarters, awayStarters)
	}
	return nil
}

func countStartingPlayers(players []matchstate.Player) int {
	count := 0
	for _, player := range players {
		if strings.TrimSpace(player.Name) == "" || strings.EqualFold(strings.TrimSpace(player.Lineup), "bench") {
			continue
		}
		count++
	}
	return count
}

func mergeMatchConfigRoster(existing, incoming matchstate.MatchConfig) (matchstate.MatchConfig, error) {
	for _, side := range []struct {
		name     string
		existing []matchstate.Player
		incoming *[]matchstate.Player
	}{
		{name: "主队", existing: existing.HomePlayers, incoming: &incoming.HomePlayers},
		{name: "客队", existing: existing.AwayPlayers, incoming: &incoming.AwayPlayers},
	} {
		if len(*side.incoming) == 0 {
			*side.incoming = side.existing
			continue
		}
		if countStartingPlayers(side.existing) >= 11 && countStartingPlayers(*side.incoming) < 11 {
			return matchstate.MatchConfig{}, fmt.Errorf("%s已有完整首发名单，不能保存为不完整阵容；请保留至少 11 名首发", side.name)
		}
	}
	return incoming, nil
}

func handleMatchAPIWithDirectorDraft(store matchstate.Repository, traceReader companion.TraceReader, demoResetter companion.DemoResetter, cfg *config.Config, llmClient *llm.Client, sources *datasource.Manager, directorDrafts *directordraft.Service, writeServices ...*operatorwrite.Service) http.HandlerFunc {
	return handleMatchAPIWithRuntime(store, traceReader, demoResetter, cfg, llmClient, sources, directorDrafts, nil, writeServices...)
}

func projectInteractionTraces(ctx context.Context, ledger interaction.Ledger, matchID string) ([]companion.Trace, error) {
	snapshotLedger, ok := ledger.(interaction.MatchSnapshotLedger)
	if !ok {
		return nil, errors.New("interaction ledger does not support match snapshots")
	}
	events, err := snapshotLedger.ListMatchSnapshot(ctx, matchID)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*companion.Trace)
	for _, event := range events {
		if event.Kind != interaction.KindTurnPlanned || len(event.TracePayload) == 0 {
			continue
		}
		var trace companion.Trace
		if err := json.Unmarshal(event.TracePayload, &trace); err != nil {
			return nil, fmt.Errorf("decode interaction trace %q: %w", event.TraceID, err)
		}
		if trace.ID == "" {
			trace.ID = event.TraceID
		}
		if trace.MatchID == "" {
			trace.MatchID = event.MatchID
		}
		if trace.UserID == "" {
			trace.UserID = event.UserID
		}
		if trace.CreatedAt.IsZero() {
			trace.CreatedAt = event.CreatedAt
		}
		if trace.ID != event.TraceID || trace.MatchID != event.MatchID || trace.UserID != event.UserID {
			return nil, fmt.Errorf("interaction trace %q correlation mismatch", event.TraceID)
		}
		byID[trace.ID] = &trace
	}
	for _, event := range events {
		trace := byID[event.TraceID]
		if trace == nil {
			continue
		}
		switch event.Kind {
		case interaction.KindMediaDelivery:
			trace.Voice = ensureVoiceMeta(trace.Voice)
			if event.MediaType != "" {
				trace.Voice.TTSMime = event.MediaType
			}
			switch event.DeliveryState {
			case "audio_ready", "completed":
				trace.Voice.TTSStatus = "ok"
			case "failed":
				trace.Voice.TTSStatus = "failed"
				trace.Voice.TTSError = event.DeliveryReason
			case "skipped":
				trace.Voice.TTSStatus = "skipped"
			}
		case interaction.KindPlaybackResult:
			trace.Voice = ensureVoiceMeta(trace.Voice)
			trace.Voice.PlaybackStatus = event.PlaybackState
		case interaction.KindDelivery:
			if event.Source == "playback" && event.DeliveryState != "" {
				trace.Voice = ensureVoiceMeta(trace.Voice)
				trace.Voice.PlaybackStatus = event.DeliveryState
			}
		}
	}
	traces := make([]companion.Trace, 0, len(byID))
	for _, trace := range byID {
		traces = append(traces, *trace)
	}
	sort.SliceStable(traces, func(left, right int) bool {
		if traces[left].CreatedAt.Equal(traces[right].CreatedAt) {
			return traces[left].ID > traces[right].ID
		}
		return traces[left].CreatedAt.After(traces[right].CreatedAt)
	})
	return traces, nil
}

func listInteractionTraces(ctx context.Context, ledger interaction.Ledger, matchID string, limit int) ([]companion.Trace, error) {
	traces, err := projectInteractionTraces(ctx, ledger, matchID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if len(traces) > limit {
		traces = traces[:limit]
	}
	return traces, nil
}

func getInteractionTrace(ctx context.Context, ledger interaction.Ledger, matchID, traceID string) (companion.Trace, error) {
	traces, err := projectInteractionTraces(ctx, ledger, matchID)
	if err != nil {
		return companion.Trace{}, err
	}
	for _, trace := range traces {
		if trace.ID == traceID {
			return trace, nil
		}
	}
	return companion.Trace{}, companion.ErrTraceNotFound
}

func handleMatchAPIWithRuntime(store matchstate.Repository, traceReader companion.TraceReader, demoResetter companion.DemoResetter, cfg *config.Config, llmClient *llm.Client, sources *datasource.Manager, directorDrafts *directordraft.Service, interactionLedger interaction.Ledger, writeServices ...*operatorwrite.Service) http.HandlerFunc {
	operatorWrites := selectedOperatorWriteService(writeServices)
	return func(w http.ResponseWriter, r *http.Request) {
		if !applyCORS(w, r, cfg) {
			return
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}

		path := strings.TrimPrefix(r.URL.Path, "/api/matches/")
		parts := strings.Split(strings.Trim(path, "/"), "/")
		if len(parts) < 2 || parts[0] == "" {
			http.NotFound(w, r)
			return
		}

		matchID := parts[0]
		resource := parts[1]
		switch {
		case r.Method == http.MethodGet && resource == "interaction" && len(parts) == 2:
			if !validAPIToken(r, cfg) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if interactionLedger == nil {
				writeJSON(w, http.StatusOK, map[string]any{"events": []interaction.Event{}, "nextCursor": "", "hasMore": false, "projectionScope": "all", "journey": interaction.Journey{}, "audit": evals.InteractionAuditReport{}})
				return
			}
			limit := 100
			if value := r.URL.Query().Get("limit"); value != "" {
				if parsed, err := strconv.Atoi(value); err == nil && parsed > 0 {
					limit = parsed
				}
			}
			userID := strings.TrimSpace(r.URL.Query().Get("userId"))
			if userID == "" {
				http.Error(w, "userId is required", http.StatusBadRequest)
				return
			}
			page := interaction.Page{}
			var err error
			if pageable, ok := interactionLedger.(interaction.PageableLedger); ok {
				page, err = pageable.ListPage(r.Context(), interaction.PageQuery{
					UserID: userID, MatchID: matchID, Limit: limit, Cursor: strings.TrimSpace(r.URL.Query().Get("cursor")),
				})
			} else {
				page.Events, err = interactionLedger.List(r.Context(), userID, matchID, limit)
			}
			if err != nil {
				if errors.Is(err, interaction.ErrInvalidCursor) {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			projectionEvents := page.Events
			projectionScope := "page"
			if snapshot, ok := interactionLedger.(interaction.SnapshotLedger); ok {
				projectionEvents, err = snapshot.ListSnapshot(r.Context(), userID, matchID)
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				projectionScope = "all"
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"events": page.Events, "nextCursor": page.NextCursor, "hasMore": page.HasMore(),
				"projectionScope": projectionScope,
				"journey":         interaction.ProjectJourney(projectionEvents), "audit": evals.AuditInteractions(projectionEvents),
			})
		case r.Method == http.MethodPost && resource == "start" && len(parts) == 2:
			if !validAPIToken(r, cfg) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			var matchConfig matchstate.MatchConfig
			body, err := decodeOperatorJSON(w, r, &matchConfig)
			if err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			if err := validateNewMatchConfig(matchConfig); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if strings.TrimSpace(matchConfig.Lifecycle) == "" {
				matchConfig.Lifecycle = matchstate.LifecycleScheduled
			}
			executeOperatorWrite(w, r, operatorWrites, matchID, "match.start", body, func(_ context.Context) (operatorwrite.Response, error) {
				if sources != nil {
					sources.Stop(matchID)
				}
				if err := store.Reset(matchID); err != nil {
					return operatorwrite.Response{}, operatorError(http.StatusBadRequest, err)
				}
				if demoResetter != nil {
					if err := demoResetter.Reset(matchID); err != nil {
						return operatorwrite.Response{}, operatorError(http.StatusBadRequest, err)
					}
				}
				savedConfig, snapshot, err := store.SetConfig(matchID, matchConfig)
				if err != nil {
					return operatorwrite.Response{}, operatorError(http.StatusBadRequest, err)
				}
				return operatorwrite.JSONResponse(http.StatusOK, map[string]interface{}{
					"ok":       true,
					"matchId":  matchID,
					"config":   savedConfig,
					"snapshot": snapshot,
				})
			})
		case r.Method == http.MethodPost && resource == "reset" && len(parts) == 2:
			if !validAPIToken(r, cfg) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if !isDemoMatchID(matchID) {
				http.Error(w, "reset is only available for local demo match ids", http.StatusBadRequest)
				return
			}
			executeOperatorWrite(w, r, operatorWrites, matchID, "match.reset", []byte("{}"), func(_ context.Context) (operatorwrite.Response, error) {
				if sources != nil {
					sources.Stop(matchID)
				}
				if err := store.Reset(matchID); err != nil {
					return operatorwrite.Response{}, operatorError(http.StatusBadRequest, err)
				}
				if demoResetter != nil {
					if err := demoResetter.Reset(matchID); err != nil {
						return operatorwrite.Response{}, operatorError(http.StatusBadRequest, err)
					}
				}
				return operatorwrite.JSONResponse(http.StatusOK, map[string]interface{}{
					"ok":       true,
					"matchId":  matchID,
					"snapshot": store.PublicSnapshot(matchID),
				})
			})
		case r.Method == http.MethodGet && resource == "sources" && len(parts) == 2:
			if !validAPIToken(r, cfg) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if sources == nil {
				http.Error(w, "source manager unavailable", http.StatusServiceUnavailable)
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"status": sources.Status(matchID)})
		case r.Method == http.MethodPost && resource == "sources" && len(parts) == 3 && parts[2] == "start":
			if !validAPIToken(r, cfg) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if sources == nil {
				http.Error(w, "source manager unavailable", http.StatusServiceUnavailable)
				return
			}
			var sourceConfig datasource.SourceConfig
			body, err := decodeOperatorJSON(w, r, &sourceConfig)
			if err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			executeOperatorWrite(w, r, operatorWrites, matchID, "sources.start", body, func(_ context.Context) (operatorwrite.Response, error) {
				status, err := sources.Start(matchID, sourceConfig)
				if err != nil {
					return operatorwrite.Response{}, operatorError(http.StatusBadRequest, err)
				}
				return operatorwrite.JSONResponse(http.StatusOK, map[string]interface{}{"status": status})
			})
		case r.Method == http.MethodPost && resource == "sources" && len(parts) == 3 && parts[2] == "stop":
			if !validAPIToken(r, cfg) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if sources == nil {
				http.Error(w, "source manager unavailable", http.StatusServiceUnavailable)
				return
			}
			executeOperatorWrite(w, r, operatorWrites, matchID, "sources.stop", []byte("{}"), func(_ context.Context) (operatorwrite.Response, error) {
				return operatorwrite.JSONResponse(http.StatusOK, map[string]interface{}{"status": sources.Stop(matchID)})
			})
		case r.Method == http.MethodPost && resource == "takeover" && len(parts) == 2:
			if !validAPIToken(r, cfg) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if sources == nil {
				http.Error(w, "source manager unavailable", http.StatusServiceUnavailable)
				return
			}
			executeOperatorWrite(w, r, operatorWrites, matchID, "match.takeover", []byte("{}"), func(_ context.Context) (operatorwrite.Response, error) {
				status := sources.Stop(matchID)
				policy := store.Config(matchID).Automation
				policy.Mode = matchstate.AutomationModePaused
				saved, err := store.SetAutomation(matchID, policy)
				if err != nil {
					return operatorwrite.Response{}, operatorError(http.StatusBadRequest, err)
				}
				return operatorwrite.JSONResponse(http.StatusOK, map[string]interface{}{
					"policy": saved,
					"status": status,
				})
			})
		case r.Method == http.MethodGet && resource == "automation" && len(parts) == 2:
			if !validAPIToken(r, cfg) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"policy": store.Config(matchID).Automation})
		case r.Method == http.MethodPost && resource == "automation" && len(parts) == 2:
			if !validAPIToken(r, cfg) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			var policy matchstate.AutomationPolicy
			body, err := decodeOperatorJSON(w, r, &policy)
			if err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			executeOperatorWrite(w, r, operatorWrites, matchID, "automation.set", body, func(_ context.Context) (operatorwrite.Response, error) {
				saved, err := store.SetAutomation(matchID, policy)
				if err != nil {
					return operatorwrite.Response{}, operatorError(http.StatusBadRequest, err)
				}
				return operatorwrite.JSONResponse(http.StatusOK, map[string]interface{}{"policy": saved})
			})
		case r.Method == http.MethodGet && resource == "clock" && len(parts) == 2:
			clockStore, ok := store.(matchstate.ClockRepository)
			if !ok {
				http.Error(w, "match clock unavailable", http.StatusNotImplemented)
				return
			}
			snapshot := store.PublicSnapshot(matchID)
			if !validAPIToken(r, cfg) {
				snapshot = clientSnapshot(snapshot)
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"clock":    clockStore.Clock(matchID),
				"snapshot": snapshot,
			})
		case r.Method == http.MethodPatch && resource == "clock" && len(parts) == 2:
			if _, authorized := operatorClaims(r, cfg); !authorized {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			clockStore, ok := store.(matchstate.ClockRepository)
			if !ok {
				http.Error(w, "match clock unavailable", http.StatusNotImplemented)
				return
			}
			var command matchstate.ClockCommand
			body, err := decodeOperatorJSON(w, r, &command)
			if err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			command.Source = "operator"
			executeOperatorWrite(w, r, operatorWrites, matchID, "match.clock", body, func(_ context.Context) (operatorwrite.Response, error) {
				clock, err := clockStore.SetClock(matchID, command)
				if err != nil {
					status := http.StatusBadRequest
					if errors.Is(err, matchstate.ErrClockVersionConflict) {
						status = http.StatusConflict
					}
					return operatorwrite.Response{}, operatorError(status, err)
				}
				return operatorwrite.JSONResponse(http.StatusOK, map[string]interface{}{
					"clock":    clock,
					"snapshot": store.PublicSnapshot(matchID),
				})
			})
		case r.Method == http.MethodPost && resource == "drafts" && len(parts) == 4 && parts[2] == "voice" && parts[3] == "publish":
			operator, authorized := operatorClaims(r, cfg)
			if !authorized {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if directorDrafts == nil {
				http.Error(w, "director voice draft unavailable", http.StatusServiceUnavailable)
				return
			}
			clockStore, ok := store.(matchstate.ClockRepository)
			if !ok {
				http.Error(w, "match clock unavailable", http.StatusNotImplemented)
				return
			}
			var request directordraft.Request
			body, err := decodeOperatorJSON(w, r, &request)
			if err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			executeOperatorWrite(w, r, operatorWrites, matchID, "drafts.voice.publish", body, func(operationCtx context.Context) (operatorwrite.Response, error) {
				draftCtx, cancel := context.WithTimeout(operationCtx, 45*time.Second)
				defer cancel()
				result, err := directorDrafts.Build(draftCtx, request, directordraft.MatchContext{
					MatchID: matchID,
					Config:  store.Config(matchID),
					Clock:   clockStore.Clock(matchID),
				})
				if err != nil {
					status := http.StatusBadGateway
					if errors.Is(err, directordraft.ErrNoInput) || errors.Is(err, directordraft.ErrInvalidTranscript) {
						status = http.StatusBadRequest
					} else if errors.Is(err, directordraft.ErrNotConfigured) || errors.Is(err, asr.ErrNotConfigured) {
						status = http.StatusServiceUnavailable
					}
					return operatorwrite.Response{}, operatorError(status, err)
				}
				event, err := eventFromVoiceDraft(result, store.PublicSnapshot(matchID).Score)
				if err != nil {
					return operatorwrite.Response{}, operatorError(http.StatusUnprocessableEntity, err)
				}
				event.OperatorID = operator.Subject
				applyRequestedFactStatus(&event)
				markProactiveMode(&event)
				var created matchstate.MatchEvent
				var snapshot matchstate.Snapshot
				if sources != nil {
					created, snapshot, err = sources.Ingest(operationCtx, matchID, event)
				} else if transactionalStore, supported := store.(matchstate.OperatorTransactionRepository); supported {
					created, snapshot, err = transactionalStore.CreateOperator(operationCtx, matchID, event)
				} else {
					created, snapshot, err = store.Create(matchID, event)
				}
				if err != nil {
					status := http.StatusBadRequest
					if errors.Is(err, matchstate.ErrNotFound) {
						status = http.StatusNotFound
					} else if errors.Is(err, matchstate.ErrConflict) {
						status = http.StatusConflict
					}
					return operatorwrite.Response{}, operatorError(status, err)
				}
				if transactionalStore, supported := store.(matchstate.OperatorTransactionRepository); supported {
					snapshot, err = transactionalStore.PublicSnapshotOperator(operationCtx, matchID)
				} else {
					snapshot = store.PublicSnapshot(matchID)
				}
				if err != nil {
					return operatorwrite.Response{}, err
				}
				return operatorwrite.JSONResponse(http.StatusCreated, map[string]interface{}{"event": created, "snapshot": snapshot})
			})
		case r.Method == http.MethodPost && resource == "drafts" && len(parts) == 3 && parts[2] == "voice":
			if _, authorized := operatorClaims(r, cfg); !authorized {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if directorDrafts == nil {
				http.Error(w, "director voice draft unavailable", http.StatusServiceUnavailable)
				return
			}
			var request directordraft.Request
			body, err := decodeOperatorJSON(w, r, &request)
			if err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			executeOperatorWrite(w, r, operatorWrites, matchID, "drafts.voice", body, func(operationCtx context.Context) (operatorwrite.Response, error) {
				clockStore, ok := store.(matchstate.ClockRepository)
				if !ok {
					return operatorwrite.Response{}, operatorError(http.StatusNotImplemented, errors.New("match clock unavailable"))
				}
				result, err := directorDrafts.Build(operationCtx, request, directordraft.MatchContext{
					MatchID: matchID,
					Config:  store.Config(matchID),
					Clock:   clockStore.Clock(matchID),
				})
				if err != nil {
					status := http.StatusBadGateway
					if errors.Is(err, directordraft.ErrNoInput) || errors.Is(err, directordraft.ErrInvalidTranscript) {
						status = http.StatusBadRequest
					} else if errors.Is(err, directordraft.ErrNotConfigured) || errors.Is(err, asr.ErrNotConfigured) {
						status = http.StatusServiceUnavailable
					}
					return operatorwrite.Response{}, operatorError(status, err)
				}
				return operatorwrite.JSONResponse(http.StatusOK, result)
			})
		case r.Method == http.MethodPost && resource == "facts" && len(parts) == 4:
			operator, authorized := operatorClaims(r, cfg)
			if !authorized {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			action := parts[3]
			if action != "confirm" && action != "revoke" && action != "reconcile" {
				http.NotFound(w, r)
				return
			}
			executeOperatorWrite(w, r, operatorWrites, matchID, "facts."+action, []byte("{}"), func(operationCtx context.Context) (operatorwrite.Response, error) {
				var changed matchstate.MatchEvent
				var snapshot matchstate.Snapshot
				var err error
				transactionalStore, transactional := store.(matchstate.OperatorTransactionRepository)
				switch action {
				case "confirm":
					if transactional {
						changed, snapshot, err = transactionalStore.ConfirmFactOperator(operationCtx, matchID, parts[2], operator.Subject)
					} else {
						changed, snapshot, err = store.ConfirmFact(matchID, parts[2], operator.Subject)
					}
				case "revoke":
					if transactional {
						changed, snapshot, err = transactionalStore.RevokeFactOperator(operationCtx, matchID, parts[2], operator.Subject)
					} else {
						changed, snapshot, err = store.RevokeFact(matchID, parts[2], operator.Subject)
					}
				case "reconcile":
					if transactional {
						changed, snapshot, err = transactionalStore.ReconcileFactOperator(operationCtx, matchID, parts[2], operator.Subject)
					} else {
						changed, snapshot, err = store.ReconcileFact(matchID, parts[2], operator.Subject)
					}
				}
				if err != nil {
					status := http.StatusBadRequest
					if errors.Is(err, matchstate.ErrNotFound) {
						status = http.StatusNotFound
					} else if errors.Is(err, matchstate.ErrConflict) {
						status = http.StatusConflict
					}
					return operatorwrite.Response{}, operatorError(status, err)
				}
				return operatorwrite.JSONResponse(http.StatusOK, map[string]interface{}{"event": changed, "snapshot": snapshot})
			})
		case r.Method == http.MethodPost && resource == "conflicts" && len(parts) == 4 && parts[3] == "resolve":
			operator, authorized := operatorClaims(r, cfg)
			if !authorized {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			conflictStore, supported := store.(matchstate.FactConflictRepository)
			if !supported {
				http.Error(w, "fact conflict resolution unavailable", http.StatusNotImplemented)
				return
			}
			var request struct {
				ChosenFactID    string   `json:"chosenFactId"`
				SelectedFactIDs []string `json:"selectedFactIds"`
				Reason          string   `json:"reason"`
			}
			body, err := decodeOperatorJSON(w, r, &request)
			if err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			selectedFactIDs := append([]string(nil), request.SelectedFactIDs...)
			if len(selectedFactIDs) == 0 && strings.TrimSpace(request.ChosenFactID) != "" {
				var target matchstate.FactConflict
				for _, conflict := range conflictStore.FactConflicts(matchID) {
					if conflict.ID == parts[2] && conflict.Status == matchstate.ConflictStatusOpen {
						target = conflict
						break
					}
				}
				selectedFactIDs, err = matchstate.CompatibleSelectionForLegacyChoice(target, request.ChosenFactID)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
			}
			preferredFactID := strings.TrimSpace(request.ChosenFactID)
			if preferredFactID == "" && len(selectedFactIDs) > 0 {
				preferredFactID = strings.TrimSpace(selectedFactIDs[0])
			}
			existingByFactID := make(map[string]matchstate.MatchEvent)
			for _, event := range store.Events(matchID) {
				if event.Status == "active" {
					existingByFactID[event.FactID] = event
				}
			}
			executeOperatorWrite(w, r, operatorWrites, matchID, "conflicts.resolve", body, func(operationCtx context.Context) (operatorwrite.Response, error) {
				var conflict matchstate.FactConflict
				var changedEvents []matchstate.MatchEvent
				var snapshot matchstate.Snapshot
				var err error
				if transactionalStore, transactional := store.(matchstate.FactConflictSelectionTransactionRepository); transactional {
					conflict, changedEvents, snapshot, err = transactionalStore.ResolveFactConflictSelectionOperator(
						operationCtx, matchID, parts[2], selectedFactIDs, operator.Subject, request.Reason,
					)
				} else if selectionStore, selectable := store.(matchstate.FactConflictSelectionRepository); selectable {
					conflict, changedEvents, snapshot, err = selectionStore.ResolveFactConflictSelection(
						matchID, parts[2], selectedFactIDs, operator.Subject, request.Reason,
					)
				} else if len(selectedFactIDs) == 1 {
					var changed matchstate.MatchEvent
					conflict, changed, snapshot, err = conflictStore.ResolveFactConflict(matchID, parts[2], selectedFactIDs[0], operator.Subject, request.Reason)
					if changed.ID != "" {
						changedEvents = []matchstate.MatchEvent{changed}
					}
				} else {
					err = fmt.Errorf("%w: compatible fact selection is unavailable", matchstate.ErrInvalid)
				}
				if err != nil {
					status := http.StatusBadRequest
					if errors.Is(err, matchstate.ErrNotFound) {
						status = http.StatusNotFound
					} else if errors.Is(err, matchstate.ErrConflict) {
						status = http.StatusConflict
					}
					return operatorwrite.Response{}, operatorError(status, err)
				}
				primary := existingByFactID[preferredFactID]
				for _, event := range changedEvents {
					if event.FactID == preferredFactID {
						primary = event
						break
					}
				}
				return operatorwrite.JSONResponse(http.StatusOK, map[string]interface{}{
					"conflict": conflict,
					"event":    primary,
					"events":   changedEvents,
					"snapshot": snapshot,
				})
			})
		case r.Method == http.MethodGet && resource == "facts" && len(parts) == 4 && parts[3] == "revisions":
			if _, authorized := operatorClaims(r, cfg); !authorized {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"revisions": store.FactRevisions(matchID, parts[2]),
			})
		case r.Method == http.MethodGet && resource == "config" && len(parts) == 2:
			matchConfig := store.Config(matchID)
			snapshot := store.PublicSnapshot(matchID)
			if !validAPIToken(r, cfg) {
				matchConfig.Integrity = matchstate.MatchIntegrity{}
				snapshot = clientSnapshot(snapshot)
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"config":   matchConfig,
				"snapshot": snapshot,
			})
		case r.Method == http.MethodPost && resource == "config" && len(parts) == 2:
			if !validAPIToken(r, cfg) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			var config matchstate.MatchConfig
			body, err := decodeOperatorJSON(w, r, &config)
			if err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			config, err = mergeMatchConfigRoster(store.Config(matchID), config)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			executeOperatorWrite(w, r, operatorWrites, matchID, "config.set", body, func(_ context.Context) (operatorwrite.Response, error) {
				saved, _, err := store.SetConfig(matchID, config)
				if err != nil {
					return operatorwrite.Response{}, operatorError(http.StatusBadRequest, err)
				}
				return operatorwrite.JSONResponse(http.StatusOK, map[string]interface{}{
					"config":   saved,
					"snapshot": store.PublicSnapshot(matchID),
				})
			})
		case r.Method == http.MethodPost && resource == "lifecycle" && len(parts) == 2:
			operator, authorized := operatorClaims(r, cfg)
			if !authorized {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			var request struct {
				Lifecycle string `json:"lifecycle"`
			}
			body, err := decodeOperatorJSON(w, r, &request)
			if err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			executeOperatorWrite(w, r, operatorWrites, matchID, "lifecycle.set", body, func(_ context.Context) (operatorwrite.Response, error) {
				lifecycleStore, ok := store.(matchstate.LifecycleRepository)
				if !ok {
					return operatorwrite.Response{}, operatorError(http.StatusNotImplemented, errors.New("match lifecycle unavailable"))
				}
				saved, err := lifecycleStore.SetLifecycle(matchID, request.Lifecycle)
				if err != nil {
					status := http.StatusBadRequest
					if errors.Is(err, matchstate.ErrNotFound) {
						status = http.StatusNotFound
					}
					return operatorwrite.Response{}, operatorError(status, err)
				}
				return operatorwrite.JSONResponse(http.StatusOK, map[string]interface{}{
					"config": saved, "snapshot": store.PublicSnapshot(matchID), "operatorId": operator.Subject,
				})
			})
		case r.Method == http.MethodGet && resource == "events" && len(parts) == 2:
			events := store.PublicEvents(matchID)
			operatorView := validAPIToken(r, cfg)
			if operatorView {
				events = operatorAuditEvents(store.Events(matchID), events)
			}
			if events == nil {
				events = []matchstate.MatchEvent{}
			}
			response := map[string]interface{}{"events": events}
			if operatorView {
				if conflictStore, supported := store.(matchstate.FactConflictRepository); supported {
					conflicts := conflictStore.FactConflicts(matchID)
					if conflicts == nil {
						conflicts = []matchstate.FactConflict{}
					}
					response["conflicts"] = conflicts
				}
			}
			writeJSON(w, http.StatusOK, response)
		case r.Method == http.MethodGet && resource == "state" && len(parts) == 2:
			snapshot := store.PublicSnapshot(matchID)
			if !validAPIToken(r, cfg) {
				snapshot = clientSnapshot(snapshot)
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"snapshot": snapshot,
			})
		case r.Method == http.MethodGet && resource == "traces" && len(parts) == 2:
			if !validAPIToken(r, cfg) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			limit := 50
			if value := r.URL.Query().Get("limit"); value != "" {
				if parsed, err := strconv.Atoi(value); err == nil {
					limit = parsed
				}
			}
			var traces []companion.Trace
			var err error
			if interactionLedger != nil {
				traces, err = listInteractionTraces(r.Context(), interactionLedger, matchID, limit)
			} else {
				traces, err = traceReader.ListTraces(r.Context(), matchID, limit)
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"traces": traces,
			})
		case r.Method == http.MethodGet && resource == "traces" && len(parts) == 3:
			if !validAPIToken(r, cfg) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			var trace companion.Trace
			var err error
			if interactionLedger != nil {
				trace, err = getInteractionTrace(r.Context(), interactionLedger, matchID, parts[2])
			} else {
				trace, err = traceReader.GetTrace(r.Context(), matchID, parts[2])
			}
			if err != nil {
				status := http.StatusInternalServerError
				if errors.Is(err, companion.ErrTraceNotFound) {
					status = http.StatusNotFound
				}
				http.Error(w, err.Error(), status)
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"trace": trace,
			})
		case r.Method == http.MethodGet && resource == "memory-audit" && len(parts) == 2:
			if !validAPIToken(r, cfg) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			entries := make([]memoryAuditEntry, 0)
			if snapshotLedger, ok := interactionLedger.(interaction.MatchSnapshotLedger); ok {
				events, err := snapshotLedger.ListMatchSnapshot(r.Context(), matchID)
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				for _, event := range events {
					if event.Kind != interaction.KindMemoryControl {
						continue
					}
					entries = append(entries, memoryAuditEntry{
						ID: event.ID, Action: event.MemoryAction, Kind: event.MemoryKind,
						Count: event.MemoryCount, MemoryIDs: append([]string(nil), event.FactIDs...),
						Source: event.Source, CreatedAt: event.CreatedAt,
					})
				}
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"events": entries})
		case r.Method == http.MethodPost && resource == "events" && len(parts) == 2:
			operator, authorized := operatorClaims(r, cfg)
			if !authorized {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			var ev matchstate.MatchEvent
			body, err := decodeOperatorJSON(w, r, &ev)
			if err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			ev.OperatorID = operator.Subject
			applyRequestedFactStatus(&ev)
			markProactiveMode(&ev)
			executeOperatorWrite(w, r, operatorWrites, matchID, "events.create", body, func(operationCtx context.Context) (operatorwrite.Response, error) {
				var created matchstate.MatchEvent
				var snapshot matchstate.Snapshot
				var err error
				if sources != nil {
					created, snapshot, err = sources.Ingest(operationCtx, matchID, ev)
				} else {
					if transactionalStore, ok := store.(matchstate.OperatorTransactionRepository); ok {
						created, snapshot, err = transactionalStore.CreateOperator(operationCtx, matchID, ev)
					} else {
						created, snapshot, err = store.Create(matchID, ev)
					}
				}
				if err != nil {
					status := http.StatusBadRequest
					if errors.Is(err, matchstate.ErrNotFound) {
						status = http.StatusNotFound
					} else if errors.Is(err, matchstate.ErrConflict) {
						status = http.StatusConflict
					}
					return operatorwrite.Response{}, operatorError(status, err)
				}
				if transactionalStore, ok := store.(matchstate.OperatorTransactionRepository); ok {
					snapshot, err = transactionalStore.PublicSnapshotOperator(operationCtx, matchID)
				} else {
					snapshot = store.PublicSnapshot(matchID)
				}
				if err != nil {
					return operatorwrite.Response{}, err
				}
				return operatorwrite.JSONResponse(http.StatusCreated, map[string]interface{}{
					"event":    created,
					"snapshot": snapshot,
				})
			})
		case r.Method == http.MethodPost && resource == "events" && len(parts) == 4 && parts[3] == "correct":
			operator, authorized := operatorClaims(r, cfg)
			if !authorized {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			var ev matchstate.MatchEvent
			body, err := decodeOperatorJSON(w, r, &ev)
			if err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			correctionReason, _ := ev.Evidence["correctionReason"].(string)
			if strings.TrimSpace(correctionReason) == "" {
				http.Error(w, "correction reason is required", http.StatusBadRequest)
				return
			}
			ev.OperatorID = operator.Subject
			applyRequestedFactStatus(&ev)
			markProactiveMode(&ev)
			executeOperatorWrite(w, r, operatorWrites, matchID, "events.correct", body, func(operationCtx context.Context) (operatorwrite.Response, error) {
				var corrected matchstate.MatchEvent
				var snapshot matchstate.Snapshot
				var err error
				if transactionalStore, ok := store.(matchstate.OperatorTransactionRepository); ok {
					corrected, snapshot, err = transactionalStore.CorrectOperator(operationCtx, matchID, parts[2], ev)
				} else {
					corrected, snapshot, err = store.Correct(matchID, parts[2], ev)
				}
				if err != nil {
					status := http.StatusBadRequest
					if errors.Is(err, matchstate.ErrNotFound) {
						status = http.StatusNotFound
					}
					return operatorwrite.Response{}, operatorError(status, err)
				}
				if transactionalStore, ok := store.(matchstate.OperatorTransactionRepository); ok {
					snapshot, err = transactionalStore.PublicSnapshotOperator(operationCtx, matchID)
				} else {
					snapshot = store.PublicSnapshot(matchID)
				}
				if err != nil {
					return operatorwrite.Response{}, err
				}
				return operatorwrite.JSONResponse(http.StatusOK, map[string]interface{}{
					"event":    corrected,
					"snapshot": snapshot,
				})
			})
		default:
			http.NotFound(w, r)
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
		event.ProactiveText = fallbackProactiveText(*event)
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
