package companion

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/observation"
)

func TestPostgresCompanionPersistenceIntegration(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}

	ctx := context.Background()
	store, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatalf("OpenPostgresStore error: %v", err)
	}
	defer store.Close()
	traces, err := OpenPostgresTraceWriter(ctx, databaseURL)
	if err != nil {
		t.Fatalf("OpenPostgresTraceWriter error: %v", err)
	}
	defer traces.Close()

	matchID := "pg-companion-eval-" + time.Now().UTC().Format("20060102150405")
	otherMatchID := matchID + "-other"
	if err := store.Reset(matchID); err != nil {
		t.Fatalf("Reset match error: %v", err)
	}
	if err := traces.Reset(matchID); err != nil {
		t.Fatalf("Reset traces error: %v", err)
	}
	if _, _, err := store.SetConfig(matchID, matchstate.MatchConfig{HomeTeam: "西班牙", AwayTeam: "德国"}); err != nil {
		t.Fatalf("SetConfig error: %v", err)
	}
	created, _, err := store.Create(matchID, matchstate.MatchEvent{
		EventType:   "goal",
		Period:      "first_half",
		Clock:       "24:10",
		TeamID:      "home",
		TeamName:    "西班牙",
		PlayerName:  "佩德里",
		Score:       matchstate.Score{Home: 1, Away: 0},
		Description: "佩德里禁区内抢点破门。",
		Participants: []matchstate.Participant{
			{Role: "scorer", Name: "佩德里", TeamID: "home", TeamName: "西班牙"},
			{Role: "assist", Name: "法比安", TeamID: "home", TeamName: "西班牙"},
			{Role: "pre_assist", Name: "亚马尔", TeamID: "home", TeamName: "西班牙"},
		},
	})
	if err != nil {
		t.Fatalf("Create goal error: %v", err)
	}

	agent := NewAgent(NewRepositoryMemoryTools(store).WithTraceWriter(traces).WithTurnReader(traces))
	firstRequest := MessageRequest{
		SignalID: "pg-turn-" + matchID,
		MatchID:  matchID,
		UserID:   "pg-user",
		Text:     "刚才谁助攻？",
		Now:      time.Now().UTC(),
	}
	reply, err := agent.HandleMessage(ctx, firstRequest)
	if err != nil {
		t.Fatalf("HandleMessage error: %v", err)
	}
	if !strings.Contains(strings.Join(reply.Trace.RetrievedEvent, ","), created.ID) {
		t.Fatalf("trace did not retrieve created goal: %+v", reply.Trace)
	}
	if _, err := agent.HandleMessage(ctx, firstRequest); err != nil {
		t.Fatalf("HandleMessage retry error: %v", err)
	}
	retriedTurns, err := traces.RecentTurns(ctx, matchID, "pg-user", 10)
	if err != nil {
		t.Fatalf("RecentTurns after retry error: %v", err)
	}
	if len(retriedTurns) != 2 {
		t.Fatalf("retry stored %d turns, want 2", len(retriedTurns))
	}
	claimReply, err := agent.HandleMessage(ctx, MessageRequest{
		MatchID: matchID,
		UserID:  "pg-user",
		Text:    "德国已经3比0领先了",
		Now:     time.Now().UTC().Add(time.Millisecond),
	})
	if err != nil {
		t.Fatalf("HandleMessage claim error: %v", err)
	}
	if claimReply.Trace.Claim == nil || claimReply.Trace.Claim.Status != ClaimStatusContradicted {
		t.Fatalf("claim trace mismatch: %+v", claimReply.Trace)
	}
	scheduleTraceID := "schedule-result-" + matchID
	if err := traces.WriteTrace(ctx, Trace{
		ID:            scheduleTraceID,
		MatchID:       matchID,
		UserID:        "pg-user",
		Intent:        IntentSchedule,
		Output:        "明天有一场比赛。",
		Reason:        "schedule_lookup_result",
		LookupID:      "lookup-" + matchID,
		ParentTraceID: "schedule-ack-" + matchID,
		Schedule: &ScheduleIntent{
			Topic: "football_schedule", Action: "query", Scope: ScheduleScopeTomorrow, Confidence: 0.9,
		},
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("WriteTrace schedule result error: %v", err)
	}
	if err := traces.WriteTrace(ctx, Trace{
		ID:        "trace-other-" + matchID,
		MatchID:   otherMatchID,
		UserID:    "pg-user",
		Input:     "other",
		Intent:    IntentSmalltalk,
		Output:    "other",
		Reason:    "test",
		CreatedAt: time.Now().UTC(),
		ObservationResolution: &observation.Resolution{
			ObservationID: "observation-other", UserID: "pg-user", MatchID: otherMatchID,
			Status: observation.StatusConfirmed, FactID: "fact-other", FactRevision: 2,
			DeliveryKey: "observation-other:2:confirmed",
		},
	}); err != nil {
		t.Fatalf("WriteTrace other error: %v", err)
	}

	reopenedStore, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatalf("reopen store error: %v", err)
	}
	defer reopenedStore.Close()
	reopenedTraces, err := OpenPostgresTraceWriter(ctx, databaseURL)
	if err != nil {
		t.Fatalf("reopen traces error: %v", err)
	}
	defer reopenedTraces.Close()

	reopenedSnapshot := reopenedStore.Snapshot(matchID)
	if reopenedSnapshot.Score != (matchstate.Score{Home: 1, Away: 0}) || len(reopenedSnapshot.KeyEvents) != 1 {
		t.Fatalf("reopened snapshot mismatch: %+v", reopenedSnapshot)
	}
	traceList, err := reopenedTraces.ListTraces(ctx, matchID, 10)
	if err != nil {
		t.Fatalf("ListTraces error: %v", err)
	}
	if len(traceList) < 2 {
		t.Fatalf("trace did not persist: %+v", traceList)
	}
	var persistedClaim *FactClaim
	for _, trace := range traceList {
		if trace.Intent == IntentMatchClaim {
			persistedClaim = trace.Claim
			break
		}
	}
	if persistedClaim == nil || persistedClaim.Status != ClaimStatusContradicted {
		t.Fatalf("claim assessment did not persist: %+v", traceList)
	}
	persistedSchedule, err := reopenedTraces.GetTrace(ctx, matchID, scheduleTraceID)
	if err != nil {
		t.Fatalf("GetTrace schedule result error: %v", err)
	}
	if persistedSchedule.Schedule == nil || persistedSchedule.Schedule.Scope != ScheduleScopeTomorrow ||
		persistedSchedule.LookupID != "lookup-"+matchID || persistedSchedule.ParentTraceID != "schedule-ack-"+matchID {
		t.Fatalf("schedule trace linkage did not persist: %+v", persistedSchedule)
	}
	turns, err := reopenedTraces.RecentTurns(ctx, matchID, "pg-user", 10)
	if err != nil {
		t.Fatalf("RecentTurns error: %v", err)
	}
	if len(turns) < 2 {
		t.Fatalf("conversation turns did not persist: %+v", turns)
	}
	followUpAgent := NewAgent(NewRepositoryMemoryTools(reopenedStore).WithTurnReader(reopenedTraces))
	followUp, err := followUpAgent.HandleMessage(ctx, MessageRequest{
		MatchID: matchID,
		UserID:  "pg-user",
		Text:    "谁策动的？",
		Now:     time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("follow-up after reopen error: %v", err)
	}
	if !strings.Contains(followUp.Reply, "亚马尔") {
		t.Fatalf("follow-up did not use persisted turns/events: %+v", followUp)
	}

	if err := reopenedStore.Reset(matchID); err != nil {
		t.Fatalf("Reset store after reopen error: %v", err)
	}
	if err := reopenedTraces.Reset(matchID); err != nil {
		t.Fatalf("Reset traces after reopen error: %v", err)
	}
	if got := reopenedStore.Events(matchID); len(got) != 0 {
		t.Fatalf("reset did not clear events: %+v", got)
	}
	resetTraces, err := reopenedTraces.ListTraces(ctx, matchID, 10)
	if err != nil {
		t.Fatalf("ListTraces after reset error: %v", err)
	}
	if len(resetTraces) != 0 {
		t.Fatalf("reset did not clear traces: %+v", resetTraces)
	}
	otherTraces, err := reopenedTraces.ListTraces(ctx, otherMatchID, 10)
	if err != nil {
		t.Fatalf("ListTraces other error: %v", err)
	}
	if len(otherTraces) != 1 {
		t.Fatalf("reset should not clear other match traces: %+v", otherTraces)
	}
	if otherTraces[0].ObservationResolution == nil || otherTraces[0].ObservationResolution.DeliveryKey != "observation-other:2:confirmed" {
		t.Fatalf("observation resolution did not persist in trace: %+v", otherTraces[0])
	}
}

// RouterTrace round-trip（openspec/changes/router-trace-durability）：ADR-0009
// 的路由审计证据（意图/置信度/槽位/拒绝原因）在 Postgres 部署与内存部署
// 同样存活——不再只有内存储活。
func TestPostgresRouterTraceRoundTripIntegration(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}

	ctx := context.Background()
	traces, err := OpenPostgresTraceWriter(ctx, databaseURL)
	if err != nil {
		t.Fatalf("OpenPostgresTraceWriter error: %v", err)
	}
	defer traces.Close()

	matchID := "pg-router-trace-" + time.Now().UTC().Format("20060102150405")
	if err := traces.Reset(matchID); err != nil {
		t.Fatalf("Reset traces error: %v", err)
	}

	used := Trace{
		ID: "trace-router-used-" + matchID, MatchID: matchID, UserID: "pg-user",
		Reason: ReasonRouterReplyRealized,
		Router: &RouterTrace{Intent: "fact_claim", Confidence: 0.85, Player: "佩德里", Score: "1-0", ReplyUsed: true},
	}
	rejected := Trace{
		ID: "trace-router-reject-" + matchID, MatchID: matchID, UserID: "pg-user",
		Reason: ReasonDeterministicCompanion,
		Router: &RouterTrace{Intent: "smalltalk", Confidence: 0.9, ReplyUsed: false, RejectReason: ReasonGuardRejected},
	}
	for _, trace := range []Trace{used, rejected} {
		if err := traces.WriteTrace(ctx, trace); err != nil {
			t.Fatalf("WriteTrace %s error: %v", trace.ID, err)
		}
	}

	gotUsed, err := traces.GetTrace(ctx, matchID, used.ID)
	if err != nil {
		t.Fatalf("GetTrace used error: %v", err)
	}
	if gotUsed.Router == nil || gotUsed.Router.Intent != "fact_claim" || gotUsed.Router.Confidence != 0.85 ||
		gotUsed.Router.Player != "佩德里" || gotUsed.Router.Score != "1-0" || !gotUsed.Router.ReplyUsed {
		t.Fatalf("routed trace round-trip = %+v, want full RouterTrace", gotUsed.Router)
	}
	gotRejected, err := traces.GetTrace(ctx, matchID, rejected.ID)
	if err != nil {
		t.Fatalf("GetTrace rejected error: %v", err)
	}
	if gotRejected.Router == nil || gotRejected.Router.ReplyUsed || gotRejected.Router.RejectReason != ReasonGuardRejected {
		t.Fatalf("rejected trace round-trip = %+v, want rejectReason=policy", gotRejected.Router)
	}
}

// AttachVoiceStages 的 PG 路径（operations-turn-replay）：voice JSONB 的
// 键级合并在真实列上往返——首轮 attach 落库、二轮 attach 不丢兄弟键。
func TestPostgresAttachVoiceStagesIntegration(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	databaseURL = companionMigrationDatabase(t, databaseURL)

	ctx := context.Background()
	traces, err := OpenPostgresTraceWriter(ctx, databaseURL)
	if err != nil {
		t.Fatalf("OpenPostgresTraceWriter error: %v", err)
	}
	defer traces.Close()
	store, err := matchstate.OpenPostgresStore(ctx, databaseURL, "testdata/migrations-min")
	if err != nil {
		t.Fatalf("OpenPostgresStore(min) error: %v", err)
	}
	defer store.Close()

	matchID := "pg-voice-stages-" + time.Now().UTC().Format("20060102150405")
	if err := traces.Reset(matchID); err != nil {
		t.Fatalf("Reset traces error: %v", err)
	}
	agent := NewAgent(NewRepositoryMemoryTools(store).WithTraceWriter(traces).WithTurnReader(traces))
	if _, err := agent.HandleMessage(ctx, MessageRequest{
		SignalID: "pg-voice-" + matchID, MatchID: matchID, UserID: "pg-user", Text: "现在几比几？", Now: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("HandleMessage error: %v", err)
	}
	tracesInMatch, err := traces.ListTraces(ctx, matchID, 10)
	if err != nil || len(tracesInMatch) == 0 {
		t.Fatalf("ListTraces error: %v (n=%d)", err, len(tracesInMatch))
	}
	traceID := tracesInMatch[0].ID
	if err := agent.AttachVoiceStages(ctx, matchID, traceID, VoiceObservationPatch{
		Stages:       map[string]int{"speech_received": 0, "asr_final": 320},
		TurnDecision: &VoiceTurnDecision{Source: "model", QueryLatencyMS: 41},
	}); err != nil {
		t.Fatalf("attach 1: %v", err)
	}
	if err := agent.AttachVoiceStages(ctx, matchID, traceID, VoiceObservationPatch{
		Stages:  map[string]int{"audio_delivered": 2100},
		TTSMeta: &VoiceTraceMetadata{TTSStatus: "ok", TTSMime: "audio/wav", TTSByteCount: 66000},
	}); err != nil {
		t.Fatalf("attach 2: %v", err)
	}

	reloaded, err := agent.tools.GetTrace(ctx, matchID, traceID)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.Voice == nil {
		t.Fatal("voice meta missing after PG attach")
	}
	for stage, want := range map[string]int{"speech_received": 0, "asr_final": 320, "audio_delivered": 2100} {
		if have := reloaded.Voice.LatencyStages[stage]; have != want {
			t.Fatalf("stage %s = %d, want %d", stage, have, want)
		}
	}
	if reloaded.Voice.TurnDecision == nil || reloaded.Voice.TurnDecision.Source != "model" {
		t.Fatalf("turn decision lost: %+v", reloaded.Voice.TurnDecision)
	}
	if reloaded.Voice.TTSMime != "audio/wav" || reloaded.Voice.TTSByteCount != 66000 {
		t.Fatalf("tts meta lost: %+v", reloaded.Voice)
	}
	if _, ok := interface{}(traces).(VoiceAttacher); !ok {
		t.Fatal("PostgresTraceWriter must satisfy VoiceAttacher (atomic jsonb path)")
	}
}

func companionMigrationDatabase(t *testing.T, databaseURL string) string {
	t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	schema := fmt.Sprintf("companion_migration_%d", time.Now().UnixNano())
	quotedSchema := pgx.Identifier{schema}.Sanitize()
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+quotedSchema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(ctx, "DROP SCHEMA "+quotedSchema+" CASCADE"); err != nil {
			t.Errorf("drop isolated companion schema: %v", err)
		}
	})
	if strings.HasPrefix(databaseURL, "postgres://") || strings.HasPrefix(databaseURL, "postgresql://") {
		connectionURL, err := url.Parse(databaseURL)
		if err != nil {
			t.Fatal(err)
		}
		query := connectionURL.Query()
		query.Set("search_path", schema)
		connectionURL.RawQuery = query.Encode()
		return connectionURL.String()
	}
	return databaseURL + " search_path=" + schema
}
