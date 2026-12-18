package privacy_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/memoryindex"
	"qiuqiu/internal/privacy"
	"qiuqiu/internal/relationship"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresPrivacyExportDeleteCoversMemoryIndexAndRecallMetadata(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	migrations, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatalf("migrations: %v", err)
	}
	migrations.Close()
	privacyStore, err := privacy.OpenPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Fatalf("privacy store: %v", err)
	}
	defer privacyStore.Close()
	privacyService := privacy.NewService(privacyStore)
	repository, err := relationship.OpenPostgresRepository(ctx, databaseURL)
	if err != nil {
		t.Fatalf("relationship repo: %v", err)
	}
	defer repository.Close()
	indexStore, err := memoryindex.OpenPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Fatalf("memory index store: %v", err)
	}
	defer indexStore.Close()
	indexService := memoryindex.NewService(indexStore, nil)
	director := relationship.NewDirector(repository).WithMemoryIndexSync(indexService)
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("raw pool: %v", err)
	}
	defer pool.Close()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	userID := "privacy-memory-user-" + suffix
	matchID := "privacy-memory-match-" + suffix
	traceID := "privacy-memory-trace-" + suffix
	defer func() {
		_, _ = pool.Exec(context.Background(), `
			DELETE FROM privacy_tombstones WHERE user_id = $1;
			DELETE FROM relationship_memory_index WHERE user_id = $1;
			DELETE FROM relationship_memories WHERE user_id = $1;
			DELETE FROM relationship_states WHERE user_id = $1;
			DELETE FROM match_companion_states WHERE user_id = $1;
			DELETE FROM interaction_decisions WHERE user_id = $1;
			DELETE FROM agent_traces WHERE user_id = $1;
			DELETE FROM conversation_turns WHERE user_id = $1;
			DELETE FROM matches WHERE id = $2
		`, userID, matchID)
	}()
	now := time.Now().UTC()
	if _, err := director.Apply(ctx, relationship.Signal{
		ID: "privacy-taste-" + suffix, Kind: relationship.SignalUserTurn, UserID: userID, MatchID: matchID, OccurredAt: now,
		User: &relationship.UserSignal{Text: "我更吃高位压迫这一套"}, Grounding: relationship.GroundedContent{Intent: "personal_share", FactMode: relationship.FactModeNone},
	}); err != nil {
		t.Fatalf("seed taste: %v", err)
	}
	if _, err := director.Apply(ctx, relationship.Signal{
		ID: "privacy-episode-" + suffix, Kind: relationship.SignalMatchEvent, UserID: userID, MatchID: matchID, OccurredAt: now.Add(time.Second),
		Episode: &relationship.MatchEpisodeInput{
			MatchID: matchID, Phase: "fulltime", HomeTeam: "西班牙", AwayTeam: "德国", Score: "2-1",
			KeyEvents: []relationship.MatchEpisodeEvent{{EventID: "goal-1", EventType: "goal", Description: "佩德里破门"}},
		},
	}); err != nil {
		t.Fatalf("seed episode: %v", err)
	}
	indexed, err := indexService.Lookup(ctx, userID)
	if err != nil || len(indexed) != 2 {
		t.Fatalf("indexed entries=%v err=%v", indexed, err)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO matches (id, home_team, away_team, updated_at) VALUES ($1, '主队', '客队', now()) ON CONFLICT (id) DO NOTHING`, matchID); err != nil {
		t.Fatalf("insert match: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO agent_traces (id, match_id, user_id, input, intent, output, reason, memory_recall, created_at, expires_at)
		VALUES ($1, $2, $3, 'hello', 'smalltalk', 'hi', 'test', $4, now(), now() + interval '1 day')
	`, traceID, matchID, userID, `{"enabled":true,"strategy":"hybrid","selected":[{"memoryId":"memory_x","kind":"taste_evidence","finalScore":0.5,"selected":true}]}`); err != nil {
		t.Fatalf("insert trace: %v", err)
	}

	export, err := privacyService.Export(ctx, userID)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if len(export.RelationshipMemories) != 2 {
		t.Fatalf("export memories = %+v", export.RelationshipMemories)
	}
	if len(export.RelationshipMemoryIndex) != 2 {
		t.Fatalf("export memory index = %+v", export.RelationshipMemoryIndex)
	}
	for _, entry := range export.RelationshipMemoryIndex {
		if _, exists := entry["embedding"]; exists {
			t.Fatalf("export leaked raw embedding: %+v", entry)
		}
		if _, exists := entry["embedding"]; !exists {
			if hasRawVectorValue(entry) {
				t.Fatalf("export leaked vector value: %+v", entry)
			}
		}
	}
	if len(export.AgentTraces) != 1 {
		t.Fatalf("export traces = %+v", export.AgentTraces)
	}
	if _, exists := export.AgentTraces[0]["memory_recall"]; !exists {
		t.Fatalf("export trace missing memory_recall metadata: %+v", export.AgentTraces[0])
	}
	serialized, _ := json.Marshal(export)
	for _, forbidden := range []string{"embedding\":[", "api_key", "apiKey", "Authorization"} {
		if strings.Contains(string(serialized), forbidden) {
			t.Fatalf("export serialized leaked %q", forbidden)
		}
	}

	// Deleting one memory removes it from both master and export.
	var tasteID string
	for _, memory := range export.RelationshipMemories {
		if memory["kind"] == relationship.MemoryKindTasteEvidence {
			tasteID, _ = memory["id"].(string)
		}
	}
	if tasteID == "" {
		t.Fatalf("missing taste memory in export: %+v", export.RelationshipMemories)
	}
	if _, err := director.DeleteMemory(ctx, userID, tasteID, now.Add(2*time.Second)); err != nil {
		t.Fatalf("delete memory: %v", err)
	}
	afterDeleteExport, err := privacyService.Export(ctx, userID)
	if err != nil {
		t.Fatalf("export after delete: %v", err)
	}
	if len(afterDeleteExport.RelationshipMemories) != 1 || len(afterDeleteExport.RelationshipMemoryIndex) != 1 {
		t.Fatalf("export after delete memories=%+v index=%+v", afterDeleteExport.RelationshipMemories, afterDeleteExport.RelationshipMemoryIndex)
	}
	afterDeleteJSON, _ := json.Marshal(afterDeleteExport)
	if strings.Contains(string(afterDeleteJSON), tasteID) {
		sections := map[string]any{
			"relationshipStates": afterDeleteExport.RelationshipStates,
			"memories":           afterDeleteExport.RelationshipMemories,
			"index":              afterDeleteExport.RelationshipMemoryIndex,
			"decisions":          afterDeleteExport.InteractionDecisions,
			"traces":             afterDeleteExport.AgentTraces,
			"ledger":             afterDeleteExport.InteractionLedger,
			"matchStates":        afterDeleteExport.MatchStates,
			"turns":              afterDeleteExport.ConversationTurns,
		}
		for name, section := range sections {
			raw, _ := json.Marshal(section)
			if strings.Contains(string(raw), tasteID) {
				t.Fatalf("export section %s still references forgotten memory id %q: %s", name, tasteID, raw)
			}
		}
		t.Fatalf("export after delete still references forgotten memory id %q", tasteID)
	}
	for _, memory := range afterDeleteExport.RelationshipMemories {
		if memory["id"] == tasteID {
			t.Fatalf("export after delete still contains forgotten memory: %+v", memory)
		}
	}
	for _, entry := range afterDeleteExport.RelationshipMemoryIndex {
		if entry["memory_id"] == tasteID {
			t.Fatalf("export after delete still indexes forgotten memory: %+v", entry)
		}
	}
	stateBeforeDeletion, _ := repository.Load(ctx, userID, matchID)
	var episodeSummary string
	for _, memory := range stateBeforeDeletion.Memories {
		if memory.Kind == relationship.MemoryKindMatchEpisode {
			var payload relationship.MatchEpisodePayload
			if json.Unmarshal(memory.Payload, &payload) == nil {
				episodeSummary = payload.Summary
			}
		}
	}
	if strings.Contains(episodeSummary, "高位压迫") {
		t.Fatalf("episode summary kept deleted taste subject: %q", episodeSummary)
	}
	for _, preference := range stateBeforeDeletion.Relationship.Taste.StylePreferences {
		if preference.Subject == "高位压迫" {
			t.Fatalf("taste preference state kept deleted subject: %+v", stateBeforeDeletion.Relationship.Taste)
		}
	}

	// Privacy deletion clears index rows and all relationship memories.
	if _, err := privacyService.RequestDeletion(ctx, userID, "test"); err != nil {
		t.Fatalf("request deletion: %v", err)
	}
	if err := privacyService.ProcessDeletion(ctx, userID); err != nil {
		t.Fatalf("process deletion: %v", err)
	}
	if _, err := privacyService.Export(ctx, userID); !errors.Is(err, privacy.ErrDataDeleted) {
		t.Fatalf("export after deletion error = %v, want ErrDataDeleted", err)
	}
	var indexCount, memoryCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM relationship_memory_index WHERE user_id = $1`, userID).Scan(&indexCount); err != nil {
		t.Fatalf("count index: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM relationship_memories WHERE user_id = $1`, userID).Scan(&memoryCount); err != nil {
		t.Fatalf("count memories: %v", err)
	}
	if indexCount != 0 || memoryCount != 0 {
		t.Fatalf("privacy deletion left index=%d memories=%d", indexCount, memoryCount)
	}
	remaining, _ := indexService.Lookup(ctx, userID)
	if len(remaining) != 0 {
		t.Fatalf("index lookup after deletion = %+v", remaining)
	}
}

func hasRawVectorValue(entry map[string]any) bool {
	for _, value := range entry {
		text, ok := value.(string)
		if !ok {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(text), "[") && strings.Contains(text, ",") && strings.Contains(text, ".") {
			if _, err := memoryindexItem(text); err == nil {
				return true
			}
		}
	}
	return false
}

func memoryindexItem(text string) ([]float32, error) {
	vector := memoryindex.ParseVector(text)
	if len(vector) == 0 {
		return nil, errors.New("not a vector")
	}
	return vector, nil
}
