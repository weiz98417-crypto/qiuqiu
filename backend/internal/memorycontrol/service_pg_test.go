package memorycontrol_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/interaction"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/memorycontrol"
	"qiuqiu/internal/memoryindex"
	"qiuqiu/internal/privacy"
	"qiuqiu/internal/relationship"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresMemoryControlDeleteClearAuditAndIndexSync(t *testing.T) {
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
	repository, err := relationship.OpenPostgresRepository(ctx, databaseURL)
	if err != nil {
		t.Fatalf("relationship repo: %v", err)
	}
	defer repository.Close()
	indexStore, err := memoryindex.OpenPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Fatalf("index store: %v", err)
	}
	defer indexStore.Close()
	indexService := memoryindex.NewService(indexStore, nil)
	ledger, err := interaction.OpenPostgresLedger(ctx, databaseURL)
	if err != nil {
		t.Fatalf("ledger: %v", err)
	}
	defer ledger.Close()
	privacyStore, err := privacy.OpenPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Fatalf("privacy store: %v", err)
	}
	defer privacyStore.Close()
	privacyService := privacy.NewService(privacyStore)
	director := relationship.NewDirector(repository).
		WithMemoryIndexSync(indexService).
		WithMemoryRecallIndex(indexService)
	service := memorycontrol.NewService(director, ledger, privacyService)
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("raw pool: %v", err)
	}
	defer pool.Close()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	userID := "memorycontrol-pg-user-" + suffix
	matchID := "memorycontrol-pg-match-" + suffix
	defer func() {
		_, _ = pool.Exec(context.Background(), `
			DELETE FROM relationship_memory_index WHERE user_id = $1;
			DELETE FROM relationship_memories WHERE user_id = $1;
			DELETE FROM relationship_states WHERE user_id = $1;
			DELETE FROM match_companion_states WHERE user_id = $1;
			DELETE FROM interaction_decisions WHERE user_id = $1;
			DELETE FROM interaction_ledger WHERE user_id = $1;
		`, userID)
	}()
	now := time.Now().UTC()
	if _, err := director.SetTalkativeness(ctx, "pg-pref-"+suffix, userID, matchID, "set", relationship.TalkativenessQuiet, now); err != nil {
		t.Fatalf("set talkativeness: %v", err)
	}
	for _, signal := range []relationship.Signal{
		{ID: "pg-taste-" + suffix, Kind: relationship.SignalUserTurn, UserID: userID, MatchID: matchID, OccurredAt: now.Add(time.Second),
			User: &relationship.UserSignal{Text: "我更吃高位压迫这一套"}, Grounding: relationship.GroundedContent{Intent: "personal_share", FactMode: relationship.FactModeNone}},
		{ID: "pg-thread-" + suffix, Kind: relationship.SignalUserTurn, UserID: userID, MatchID: matchID, OccurredAt: now.Add(2 * time.Second),
			User: &relationship.UserSignal{Text: "高位压迫轮转，下场接着聊"}, Grounding: relationship.GroundedContent{Intent: "smalltalk", FactMode: relationship.FactModeNone}},
		{ID: "pg-boundary-" + suffix, Kind: relationship.SignalUserTurn, UserID: userID, MatchID: matchID, OccurredAt: now.Add(3 * time.Second),
			User: &relationship.UserSignal{Text: "别问工作细节"}, Grounding: relationship.GroundedContent{Intent: "smalltalk", FactMode: relationship.FactModeNone}},
	} {
		if _, err := director.Apply(ctx, signal); err != nil {
			t.Fatalf("seed %s: %v", signal.ID, err)
		}
	}
	indexed, err := indexService.Lookup(ctx, userID)
	if err != nil || len(indexed) != 3 {
		t.Fatalf("indexed before delete = %+v err=%v", indexed, err)
	}
	list, err := service.List(ctx, userID)
	if err != nil || list.Total != 3 {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	var boundaryID string
	for _, memory := range list.Memories {
		if memory.Kind == relationship.MemoryKindBoundary {
			boundaryID = memory.ID
		}
	}
	if boundaryID == "" {
		t.Fatalf("missing boundary in list: %+v", list.Memories)
	}
	deletion, err := service.Delete(ctx, userID, boundaryID)
	if err != nil || !deletion.Deleted || deletion.IndexDegraded {
		t.Fatalf("delete = %+v err=%v", deletion, err)
	}
	events, err := ledger.ListUser(ctx, userID, 20)
	if err != nil {
		t.Fatalf("ledger list: %v", err)
	}
	var deleteAudit *interaction.Event
	for index := range events {
		if events[index].Kind == interaction.KindMemoryControl && events[index].MemoryAction == "delete" {
			deleteAudit = &events[index]
		}
	}
	if deleteAudit == nil || deleteAudit.MemoryKind != relationship.MemoryKindBoundary || deleteAudit.MemoryCount != 1 || deleteAudit.Source != "memory_control" || deleteAudit.MatchID != matchID {
		t.Fatalf("delete audit = %+v", deleteAudit)
	}
	raw, _ := json.Marshal(deleteAudit)
	if strings.Contains(string(raw), "工作细节") || strings.Contains(string(raw), boundaryID) || strings.Contains(string(raw), "do_not_ask") {
		t.Fatalf("delete audit leaked memory content/id: %s", raw)
	}

	indexed, _ = indexService.Lookup(ctx, userID)
	if len(indexed) != 2 {
		t.Fatalf("index after delete = %+v", indexed)
	}
	if _, exists := indexed[boundaryID]; exists {
		t.Fatalf("deleted boundary still indexed")
	}
	recalled, err := director.Apply(ctx, relationship.Signal{
		ID: "pg-recall-after-delete-" + suffix, Kind: relationship.SignalUserTurn, UserID: userID, MatchID: matchID + "-2", OccurredAt: now.Add(time.Minute),
		User: &relationship.UserSignal{Text: "那场高位压迫怎么样"}, Grounding: relationship.GroundedContent{Intent: "smalltalk", FactMode: relationship.FactModeNone},
	})
	if err != nil {
		t.Fatalf("recall after delete: %v", err)
	}
	for _, memory := range recalled.Memories {
		if memory.ID == boundaryID || memory.Kind == relationship.MemoryKindBoundary {
			t.Fatalf("deleted boundary recalled: %+v", recalled.Memories)
		}
	}

	cleared, err := service.Clear(ctx, userID, true)
	if err != nil || cleared.DeletedCount != 2 || cleared.IndexDegraded {
		t.Fatalf("clear = %+v err=%v", cleared, err)
	}
	indexed, _ = indexService.Lookup(ctx, userID)
	if len(indexed) != 0 {
		t.Fatalf("index after clear = %+v", indexed)
	}
	state, err := repository.Load(ctx, userID, matchID)
	if err != nil {
		t.Fatalf("load state after clear: %v", err)
	}
	if len(state.Memories) != 0 || len(state.Relationship.Boundaries) != 0 {
		t.Fatalf("memories/boundaries after clear = %+v / %+v", state.Memories, state.Relationship.Boundaries)
	}
	if state.Relationship.Preferences.Talkativeness != relationship.TalkativenessQuiet {
		t.Fatalf("talkativeness lost after clear: %+v", state.Relationship.Preferences)
	}
	events, _ = ledger.ListUser(ctx, userID, 20)
	var clearAudit *interaction.Event
	for index := range events {
		if events[index].Kind == interaction.KindMemoryControl && events[index].MemoryAction == "clear" {
			clearAudit = &events[index]
		}
	}
	if clearAudit == nil || clearAudit.MemoryCount != 2 || len(clearAudit.FactIDs) != 2 || clearAudit.MatchID != matchID {
		t.Fatalf("clear audit = %+v", clearAudit)
	}
	clearRaw, _ := json.Marshal(clearAudit)
	if strings.Contains(string(clearRaw), "高位压迫") || strings.Contains(string(clearRaw), "轮转") {
		t.Fatalf("clear audit leaked content: %s", clearRaw)
	}
	afterClear, err := service.List(ctx, userID)
	if err != nil || afterClear.Total != 0 {
		t.Fatalf("list after clear = %+v err=%v", afterClear, err)
	}
}
