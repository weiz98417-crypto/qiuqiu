package relationship

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"qiuqiu/internal/memoryindex"
)

func seedControlMemories(t *testing.T, director *Director, now time.Time) {
	t.Helper()
	ctx := context.Background()
	for _, signal := range []Signal{
		{ID: "seed-taste", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
			User: &UserSignal{Text: "我更吃高位压迫这一套"}, Grounding: GroundedContent{Intent: "personal_share", FactMode: FactModeNone}},
		{ID: "seed-thread", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now.Add(time.Second),
			User: &UserSignal{Text: "高位压迫轮转，下场接着聊"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone}},
		{ID: "seed-boundary", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now.Add(2 * time.Second),
			User: &UserSignal{Text: "别问工作细节"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone}},
	} {
		if _, err := director.Apply(ctx, signal); err != nil {
			t.Fatalf("seed %s: %v", signal.ID, err)
		}
	}
}

func TestListMemoriesReturnsActiveUserScopedMemoriesInCategoryOrder(t *testing.T) {
	repository := NewMemoryRepository()
	director := NewDirector(repository)
	ctx := context.Background()
	now := time.Now().UTC()
	seedControlMemories(t, director, now)
	if _, err := director.Apply(ctx, Signal{
		ID: "seed-episode", Kind: SignalMatchEvent, UserID: "user-1", MatchID: "match-1", OccurredAt: now.Add(3 * time.Second),
		Episode: &MatchEpisodeInput{
			MatchID: "match-1", Phase: "fulltime", HomeTeam: "西班牙", AwayTeam: "德国", Score: "2-1",
			KeyEvents: []MatchEpisodeEvent{{EventID: "goal-1", EventType: "goal", Description: "佩德里破门"}},
		},
	}); err != nil {
		t.Fatalf("seed episode: %v", err)
	}
	if _, err := director.Apply(ctx, Signal{
		ID: "seed-other-user", Kind: SignalUserTurn, UserID: "user-2", MatchID: "match-9", OccurredAt: now,
		User: &UserSignal{Text: "我更吃防守反击这一套"}, Grounding: GroundedContent{Intent: "personal_share", FactMode: FactModeNone},
	}); err != nil {
		t.Fatalf("seed other user: %v", err)
	}

	memories, updatedAt, err := director.ListMemories(ctx, "user-1")
	if err != nil {
		t.Fatalf("ListMemories: %v", err)
	}
	if updatedAt.IsZero() {
		t.Fatal("updatedAt should be populated")
	}
	kinds := make([]string, 0, len(memories))
	for _, memory := range memories {
		if memory.UserID != "user-1" {
			t.Fatalf("cross-user memory leaked: %+v", memory)
		}
		kinds = append(kinds, memory.Kind)
	}
	if len(kinds) != 4 || kinds[0] != MemoryKindTasteEvidence || kinds[1] != MemoryKindOpenThread || kinds[2] != MemoryKindMatchEpisode || kinds[3] != MemoryKindBoundary {
		t.Fatalf("ordered kinds = %v", kinds)
	}
}

func TestDeleteMemoryHardRemovesAndIsUserScopedIdempotent(t *testing.T) {
	repository := NewMemoryRepository()
	index := memoryindex.NewService(memoryindex.NewMemoryStore(), nil)
	director := NewDirector(repository).WithMemoryRecallIndex(index).WithMemoryIndexSync(index)
	ctx := context.Background()
	now := time.Now().UTC()
	seedControlMemories(t, director, now)
	if _, err := director.Apply(ctx, Signal{
		ID: "seed-other", Kind: SignalUserTurn, UserID: "user-2", MatchID: "match-1", OccurredAt: now,
		User: &UserSignal{Text: "我更吃高位压迫这一套"}, Grounding: GroundedContent{Intent: "personal_share", FactMode: FactModeNone},
	}); err != nil {
		t.Fatalf("seed other: %v", err)
	}
	before, _, _ := director.ListMemories(ctx, "user-1")
	var tasteID string
	for _, memory := range before {
		if memory.Kind == MemoryKindTasteEvidence {
			tasteID = memory.ID
		}
	}
	if tasteID == "" {
		t.Fatal("missing taste memory")
	}
	indexedBefore, _ := index.Lookup(ctx, "user-1")
	if _, ok := indexedBefore[tasteID]; !ok {
		t.Fatalf("index missing taste before delete: %+v", indexedBefore)
	}

	// Cross-user deletion must not see or delete user-1's memory.
	if _, err := director.DeleteMemory(ctx, "user-2", tasteID, now.Add(time.Minute)); !errors.Is(err, ErrMemoryNotFound) {
		t.Fatalf("cross-user delete error = %v, want ErrMemoryNotFound", err)
	}
	otherMemories, _, _ := director.ListMemories(ctx, "user-2")
	if len(otherMemories) != 1 {
		t.Fatalf("other user memories changed: %+v", otherMemories)
	}

	stateBefore, _ := repository.Load(ctx, "user-1", "match-1")
	deletion, err := director.DeleteMemory(ctx, "user-1", tasteID, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("DeleteMemory: %v", err)
	}
	if !deletion.Deleted || deletion.DeletedCount != 1 || deletion.MemoryKind != MemoryKindTasteEvidence || deletion.MatchID != "match-1" || deletion.IndexDegraded {
		t.Fatalf("deletion = %+v", deletion)
	}
	stateAfter, _ := repository.Load(ctx, "user-1", "match-1")
	if stateAfter.Relationship.Version != stateBefore.Relationship.Version+1 || stateAfter.Match.Version != stateBefore.Match.Version+1 {
		t.Fatalf("versions before=%d/%d after=%d/%d", stateBefore.Relationship.Version, stateBefore.Match.Version, stateAfter.Relationship.Version, stateAfter.Match.Version)
	}
	for _, memory := range stateAfter.Memories {
		if memory.ID == tasteID {
			t.Fatalf("deleted memory still in master store: %+v", stateAfter.Memories)
		}
	}
	indexedAfter, _ := index.Lookup(ctx, "user-1")
	if _, ok := indexedAfter[tasteID]; ok {
		t.Fatalf("deleted memory still indexed: %+v", indexedAfter)
	}
	if _, ok := indexedAfter[stateAfter.Memories[0].ID]; !ok || len(indexedAfter) != len(stateAfter.Memories) {
		t.Fatalf("index out of sync after delete: indexed=%+v memories=%+v", indexedAfter, stateAfter.Memories)
	}
	recall, err := director.Apply(ctx, Signal{
		ID: "after-delete-recall", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(3 * time.Minute),
		User: &UserSignal{Text: "这场的高位压迫怎么看？"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("recall after delete: %v", err)
	}
	for _, memory := range recall.Memories {
		if memory.ID == tasteID {
			t.Fatalf("deleted memory recalled: %+v", recall.Memories)
		}
	}

	if _, err := director.DeleteMemory(ctx, "user-1", tasteID, now.Add(4*time.Minute)); !errors.Is(err, ErrMemoryNotFound) {
		t.Fatalf("repeat delete error = %v, want ErrMemoryNotFound", err)
	}
	if _, err := director.DeleteMemory(ctx, "user-1", "memory_does_not_exist", now); !errors.Is(err, ErrMemoryNotFound) {
		t.Fatalf("unknown delete error = %v, want ErrMemoryNotFound", err)
	}
}

func TestDeleteBoundaryAndProcedureRulesStopsRepairAndForbiddenTopics(t *testing.T) {
	repository := NewMemoryRepository()
	director := NewDirector(repository)
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	if _, err := director.Apply(ctx, Signal{
		ID: "boundary-banter", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		User: &UserSignal{Text: "别拿这个开我玩笑了，烦", Cues: []UserCue{{Kind: CueBanterDenied, Scope: "prediction"}}},
		Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	}); err != nil {
		t.Fatalf("banter feedback: %v", err)
	}
	if _, err := director.Apply(ctx, Signal{
		ID: "boundary-work", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now.Add(time.Second),
		User: &UserSignal{Text: "别问工作细节"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	}); err != nil {
		t.Fatalf("work boundary: %v", err)
	}
	state, _ := repository.Load(ctx, "user-1", "match-1")
	if !state.Relationship.Repair.Active || len(state.Relationship.Boundaries) != 2 {
		t.Fatalf("repair=%+v boundaries=%+v", state.Relationship.Repair, state.Relationship.Boundaries)
	}
	var banterBoundaryID, workBoundaryID, procedureID string
	for _, memory := range state.Memories {
		switch memory.Kind {
		case MemoryKindBoundary:
			var payload BoundaryMemoryPayload
			_ = json.Unmarshal(memory.Payload, &payload)
			if payload.Scope == "work_details" {
				workBoundaryID = memory.ID
			} else {
				banterBoundaryID = memory.ID
			}
		case MemoryKindProcedure:
			procedureID = memory.ID
		}
	}
	if banterBoundaryID == "" || workBoundaryID == "" || procedureID == "" {
		t.Fatalf("missing seeded memories: %+v", state.Memories)
	}

	// Deleting the banter boundary clears the active repair rule and its derived
	// procedure memory immediately.
	deletion, err := director.DeleteMemory(ctx, "user-1", banterBoundaryID, now.Add(2*time.Second))
	if err != nil {
		t.Fatalf("delete banter boundary: %v", err)
	}
	if deletion.MemoryKind != MemoryKindBoundary {
		t.Fatalf("deletion = %+v", deletion)
	}
	afterBanter, _ := repository.Load(ctx, "user-1", "match-1")
	if afterBanter.Relationship.Repair.Active {
		t.Fatalf("repair should stop after deleting its boundary: %+v", afterBanter.Relationship.Repair)
	}
	if len(afterBanter.Relationship.Boundaries) != 1 || afterBanter.Relationship.Boundaries[0].Scope != "work_details" {
		t.Fatalf("boundaries = %+v", afterBanter.Relationship.Boundaries)
	}
	for _, memory := range afterBanter.Memories {
		if memory.ID == procedureID {
			t.Fatalf("derived procedure memory still present: %+v", afterBanter.Memories)
		}
	}
	followThrough, err := director.Apply(ctx, Signal{
		ID: "follow-through-after-delete", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(3 * time.Second),
		User: &UserSignal{Text: "他们为什么右路一直被打穿？"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("follow through: %v", err)
	}
	if hasAction(followThrough.Actions, ActRepair) {
		t.Fatalf("repair still triggered after boundary deletion: %v", followThrough.Actions)
	}

	// Deleting the work boundary removes it from forbidden topics.
	if _, err := director.DeleteMemory(ctx, "user-1", workBoundaryID, now.Add(4*time.Second)); err != nil {
		t.Fatalf("delete work boundary: %v", err)
	}
	afterWork, _ := repository.Load(ctx, "user-1", "match-1")
	if len(afterWork.Relationship.Boundaries) != 0 {
		t.Fatalf("boundaries after delete = %+v", afterWork.Relationship.Boundaries)
	}
	decision, err := director.Apply(ctx, Signal{
		ID: "forbidden-after-delete", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(5 * time.Second),
		User: &UserSignal{Text: "继续看球"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("next turn: %v", err)
	}
	if decision.Speech != nil && len(decision.Speech.Content.ForbiddenTopics) != 0 {
		t.Fatalf("forbidden topics after boundary deletion = %v", decision.Speech.Content.ForbiddenTopics)
	}
}

func TestDeleteProcedureMemoryClearsRepairRule(t *testing.T) {
	repository := NewMemoryRepository()
	director := NewDirector(repository)
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	if _, err := director.Apply(ctx, Signal{
		ID: "feedback-analysis", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		User: &UserSignal{Text: "你又开始讲大道理了"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	}); err != nil {
		t.Fatalf("feedback: %v", err)
	}
	state, _ := repository.Load(ctx, "user-1", "match-1")
	if !state.Relationship.Repair.Active {
		t.Fatal("repair should be active")
	}
	var procedureID string
	for _, memory := range state.Memories {
		if memory.Kind == MemoryKindProcedure {
			procedureID = memory.ID
		}
	}
	if procedureID == "" {
		t.Fatalf("memories = %+v, missing procedure", state.Memories)
	}
	if _, err := director.DeleteMemory(ctx, "user-1", procedureID, now.Add(time.Second)); err != nil {
		t.Fatalf("delete procedure: %v", err)
	}
	after, _ := repository.Load(ctx, "user-1", "match-1")
	if after.Relationship.Repair.Active {
		t.Fatalf("repair still active after procedure deletion: %+v", after.Relationship.Repair)
	}
}

func TestClearMemoriesPreservesPreferencesStageAndMatchState(t *testing.T) {
	repository := NewMemoryRepository()
	index := memoryindex.NewService(memoryindex.NewMemoryStore(), nil)
	director := NewDirector(repository).WithMemoryRecallIndex(index).WithMemoryIndexSync(index)
	ctx := context.Background()
	now := time.Now().UTC()
	if _, err := director.SetTalkativeness(ctx, "pref-quiet", "user-1", "match-1", "set", TalkativenessQuiet, now); err != nil {
		t.Fatalf("set talkativeness: %v", err)
	}
	seedControlMemories(t, director, now.Add(time.Minute))
	if _, err := director.Apply(ctx, Signal{
		ID: "clear-episode", Kind: SignalMatchEvent, UserID: "user-1", MatchID: "match-1", OccurredAt: now.Add(2 * time.Minute),
		Episode: &MatchEpisodeInput{
			MatchID: "match-1", Phase: "fulltime", HomeTeam: "西班牙", AwayTeam: "德国", Score: "2-1",
			KeyEvents: []MatchEpisodeEvent{{EventID: "goal-1", EventType: "goal", Description: "佩德里破门"}},
		},
	}); err != nil {
		t.Fatalf("seed episode: %v", err)
	}
	before, _, _ := director.ListMemories(ctx, "user-1")
	if len(before) != 4 {
		t.Fatalf("memories before clear = %+v", before)
	}
	matchBefore, _ := repository.Load(ctx, "user-1", "match-1")
	stageBefore := matchBefore.Relationship.Stage
	matchSignalBefore := matchBefore.Match.LastSignalID

	deletion, err := director.ClearMemories(ctx, "user-1", now.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("ClearMemories: %v", err)
	}
	if !deletion.Deleted || deletion.DeletedCount != 4 || deletion.MatchID != "match-1" {
		t.Fatalf("clear deletion = %+v", deletion)
	}
	after, _ := repository.Load(ctx, "user-1", "match-1")
	if len(after.Memories) != 0 {
		t.Fatalf("memories after clear = %+v", after.Memories)
	}
	if len(after.Relationship.Boundaries) != 0 || after.Relationship.Repair.Active || len(after.Relationship.Taste.StylePreferences) != 0 {
		t.Fatalf("relationship rules after clear = %+v", after.Relationship)
	}
	if after.Relationship.Preferences.Talkativeness != TalkativenessQuiet {
		t.Fatalf("talkativeness after clear = %q, want %q", after.Relationship.Preferences.Talkativeness, TalkativenessQuiet)
	}
	if after.Relationship.Stage != stageBefore {
		t.Fatalf("stage changed on clear: %q -> %q", stageBefore, after.Relationship.Stage)
	}
	if after.Match.LastSignalID != matchSignalBefore || after.Match.Version != matchBefore.Match.Version {
		t.Fatalf("match state changed on clear: before=%+v after=%+v", matchBefore.Match, after.Match)
	}
	indexed, _ := index.Lookup(ctx, "user-1")
	if len(indexed) != 0 {
		t.Fatalf("index not cleared: %+v", indexed)
	}
	second, err := director.ClearMemories(ctx, "user-1", now.Add(4*time.Minute))
	if err != nil || second.DeletedCount != 0 {
		t.Fatalf("idempotent clear = %+v err=%v", second, err)
	}
}

type conflictingMemoryRepository struct {
	*MemoryRepository
	conflicts int
	now       time.Time
}

func (repository *conflictingMemoryRepository) CompareAndSwap(ctx context.Context, expected ExpectedVersions, update StateUpdate) error {
	if repository.conflicts > 0 {
		repository.conflicts--
		state, err := repository.MemoryRepository.Load(ctx, update.Relationship.UserID, update.Match.MatchID)
		if err != nil {
			return err
		}
		state.Relationship.Version = update.Relationship.Version
		state.Match.Version = update.Match.Version
		payload, _ := json.Marshal(TasteMemoryPayload{Subject: "防守反击", Direction: "like"})
		concurrent := RelationshipMemory{
			ID: "memory_concurrent_write", UserID: update.Relationship.UserID, MatchID: update.Match.MatchID,
			Kind: MemoryKindTasteEvidence, Payload: payload, Confidence: 1, Status: "active", CreatedAt: repository.now,
		}
		state.Memories = append(state.Memories, concurrent)
		concurrentDecision := Decision{
			ID: "decision:concurrent-write", SignalID: "concurrent-write", StateVersion: update.Match.Version, CreatedAt: repository.now,
		}
		if err := repository.MemoryRepository.CompareAndSwap(ctx, expected, StateUpdate{
			Relationship: state.Relationship, Match: state.Match, Memories: state.Memories, Decision: concurrentDecision,
		}); err != nil {
			return err
		}
		return ErrConcurrentUpdate
	}
	return repository.MemoryRepository.CompareAndSwap(ctx, expected, update)
}

func TestDeleteMemoryRetriesConcurrentCASAndKeepsOtherWrites(t *testing.T) {
	base := NewMemoryRepository()
	repository := &conflictingMemoryRepository{MemoryRepository: base, conflicts: 1}
	director := NewDirector(repository)
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	repository.now = now.Add(time.Second)
	if _, err := director.Apply(ctx, Signal{
		ID: "concurrent-seed", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		User: &UserSignal{Text: "我更吃高位压迫这一套"}, Grounding: GroundedContent{Intent: "personal_share", FactMode: FactModeNone},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	state, _ := base.Load(ctx, "user-1", "match-1")
	var targetID string
	for _, memory := range state.Memories {
		if memory.Kind == MemoryKindTasteEvidence {
			targetID = memory.ID
		}
	}
	if targetID == "" {
		t.Fatal("missing seed memory")
	}
	if _, err := director.DeleteMemory(ctx, "user-1", targetID, now.Add(2*time.Second)); err != nil {
		t.Fatalf("DeleteMemory with conflict: %v", err)
	}
	after, _ := base.Load(ctx, "user-1", "match-1")
	hasConcurrent := false
	for _, memory := range after.Memories {
		if memory.ID == targetID {
			t.Fatalf("deleted memory resurrected: %+v", after.Memories)
		}
		if memory.ID == "memory_concurrent_write" {
			hasConcurrent = true
		}
	}
	if !hasConcurrent {
		t.Fatalf("concurrent write lost during delete retry: %+v", after.Memories)
	}
}
