package companion

import (
	"context"
	"os"
	"testing"
	"time"

	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/relationship"
)

func TestPostgresTraceWriterPersistsMemoryRecallAndReadsLegacyNull(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	migrations, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatalf("migrations: %v", err)
	}
	migrations.Close()
	writer, err := OpenPostgresTraceWriter(ctx, databaseURL)
	if err != nil {
		t.Fatalf("OpenPostgresTraceWriter: %v", err)
	}
	defer writer.Close()
	suffix := time.Now().UTC().Format("20060102150405.000000000")
	userID := "trace-recall-user-" + suffix
	matchID := "trace-recall-match-" + suffix
	traceID := "trace-recall-" + suffix
	legacyID := "trace-legacy-" + suffix
	now := time.Now().UTC().Truncate(time.Microsecond)
	defer func() {
		_, _ = writer.pool.Exec(context.Background(), `DELETE FROM conversation_turns WHERE match_id = $1`, matchID)
		_, _ = writer.pool.Exec(context.Background(), `DELETE FROM agent_traces WHERE match_id = $1`, matchID)
		_, _ = writer.pool.Exec(context.Background(), `DELETE FROM matches WHERE id = $1`, matchID)
	}()

	trace := Trace{
		ID: traceID, MatchID: matchID, UserID: userID, Input: "这场高位压迫怎么看", Intent: IntentSmalltalk,
		Output: "有东西。", Reason: "ok", CreatedAt: now,
		MemoryRecall: &relationship.MemoryRecall{
			Enabled: true, Strategy: "hybrid_lexical_fallback", Considered: 2, VectorDegraded: true,
			DegradedReason: "embedding_not_configured",
			Candidates: []relationship.MemoryRecallCandidate{{
				MemoryID: "memory_1", Kind: relationship.MemoryKindTasteEvidence, LexicalScore: 0.42, LexicalRank: 1,
				RRFScore: 0.5, Decay: 0.97, FinalScore: 0.48, Selected: true, Reason: "lexical",
			}},
			Selected: []relationship.MemoryRecallCandidate{{
				MemoryID: "memory_1", Kind: relationship.MemoryKindTasteEvidence, LexicalScore: 0.42, LexicalRank: 1,
				RRFScore: 0.5, Decay: 0.97, FinalScore: 0.48, Selected: true, Reason: "lexical",
			}},
		},
	}
	if err := writer.WriteTrace(ctx, trace); err != nil {
		t.Fatalf("WriteTrace: %v", err)
	}
	loaded, err := writer.GetTrace(ctx, matchID, traceID)
	if err != nil {
		t.Fatalf("GetTrace: %v", err)
	}
	if loaded.MemoryRecall == nil || !loaded.MemoryRecall.VectorDegraded || len(loaded.MemoryRecall.Selected) != 1 ||
		loaded.MemoryRecall.Selected[0].MemoryID != "memory_1" || loaded.MemoryRecall.DegradedReason != "embedding_not_configured" {
		t.Fatalf("loaded memoryRecall = %+v", loaded.MemoryRecall)
	}
	listed, err := writer.ListTraces(ctx, matchID, 10)
	if err != nil || len(listed) != 1 || listed[0].MemoryRecall == nil {
		t.Fatalf("ListTraces = %+v err=%v", listed, err)
	}

	// Legacy rows written before migration 040 have a NULL memory_recall column.
	if _, err := writer.pool.Exec(ctx, `INSERT INTO matches (id, home_team, away_team, updated_at) VALUES ($1, 'Home', 'Away', now()) ON CONFLICT (id) DO NOTHING`, matchID); err != nil {
		t.Fatalf("insert match: %v", err)
	}
	if _, err := writer.pool.Exec(ctx, `
		INSERT INTO agent_traces (id, match_id, user_id, input, intent, output, reason, created_at, expires_at)
		VALUES ($1, $2, $3, 'legacy input', 'smalltalk', 'legacy output', 'legacy', $4, now() + interval '1 day')
	`, legacyID, matchID, userID, now.Add(time.Second)); err != nil {
		t.Fatalf("insert legacy trace: %v", err)
	}
	legacy, err := writer.GetTrace(ctx, matchID, legacyID)
	if err != nil || legacy.MemoryRecall != nil {
		t.Fatalf("legacy trace = %+v err=%v", legacy, err)
	}
}
