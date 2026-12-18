package relationship

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/memoryindex"
)

type recallStubEmbedder struct {
	model     string
	enabled   bool
	calls     int
	vectors   map[string][]float32
	fail      error
}

func (embedder *recallStubEmbedder) Configured() bool { return embedder != nil && embedder.enabled }
func (embedder *recallStubEmbedder) Model() string {
	if embedder == nil {
		return ""
	}
	return embedder.model
}
func (embedder *recallStubEmbedder) EmbedBatch(_ context.Context, inputs []string) ([]memoryindex.EmbedResult, error) {
	embedder.calls++
	if embedder.fail != nil {
		return nil, embedder.fail
	}
	results := make([]memoryindex.EmbedResult, len(inputs))
	for index, input := range inputs {
		vector := embedder.vectors[input]
		if vector == nil {
			for key, candidate := range embedder.vectors {
				if len(key) > 0 && containsSubstring(input, key) {
					vector = candidate
					break
				}
			}
		}
		if vector == nil {
			vector = []float32{0, 0, 1}
		}
		results[index] = memoryindex.EmbedResult{Vector: vector, Model: embedder.model, Dimensions: len(vector)}
	}
	return results, nil
}

func containsSubstring(text, sub string) bool {
	return len(text) >= len(sub) && (text == sub || len(sub) == 0 || indexOf(text, sub) >= 0)
}

func indexOf(text, sub string) int {
	for i := 0; i+len(sub) <= len(text); i++ {
		if text[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func newHybridDirector(embedder memoryindex.Embedder, cfg RecallConfig) (*Director, *memoryindex.Service) {
	repository := NewMemoryRepository()
	service := memoryindex.NewService(memoryindex.NewMemoryStore(), embedder)
	director := NewDirector(repository).
		WithRecallConfig(cfg).
		WithMemoryRecallIndex(service).
		WithMemoryIndexSync(service)
	return director, service
}

func memoryRecallByID(trace *MemoryRecall, memoryID string) (MemoryRecallCandidate, bool) {
	if trace == nil {
		return MemoryRecallCandidate{}, false
	}
	for _, candidate := range trace.Candidates {
		if candidate.MemoryID == memoryID {
			return candidate, true
		}
	}
	return MemoryRecallCandidate{}, false
}

func TestHybridRecallLexicalTasteAndNoForcedRecall(t *testing.T) {
	director, _ := newHybridDirector(nil, DefaultRecallConfig())
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	write, err := director.Apply(ctx, Signal{
		ID: "taste-write", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		User: &UserSignal{Text: "我更吃高位压迫这一套"},
		Grounding: GroundedContent{Intent: "personal_share", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("write taste: %v", err)
	}
	if write.MemoryRecall == nil {
		t.Fatal("write decision should include recall trace")
	}

	recall, err := director.Apply(ctx, Signal{
		ID: "taste-recall", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(7 * 24 * time.Hour),
		User: &UserSignal{Text: "这场的高位压迫你怎么看？"},
		Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("recall taste: %v", err)
	}
	if len(recall.Memories) != 1 || recall.Memories[0].Kind != MemoryKindTasteEvidence {
		t.Fatalf("memories = %+v", recall.Memories)
	}
	if recall.MemoryRecall == nil || recall.MemoryRecall.Strategy != "hybrid_lexical_fallback" || !recall.MemoryRecall.VectorDegraded {
		t.Fatalf("recall trace = %+v", recall.MemoryRecall)
	}
	if recall.MemoryRecall.DegradedReason != memoryindex.DegradedReasonEmbeddingNotConfigured {
		t.Fatalf("degraded reason = %q", recall.MemoryRecall.DegradedReason)
	}
	candidate, ok := memoryRecallByID(recall.MemoryRecall, recall.Memories[0].ID)
	if !ok || !candidate.Selected || candidate.LexicalScore <= 0 || candidate.LexicalRank != 1 || candidate.Reason == "" || candidate.FinalScore <= 0 {
		t.Fatalf("candidate = %+v ok=%v", candidate, ok)
	}

	// Unrelated turn must not force a memory.
	unrelated, err := director.Apply(ctx, Signal{
		ID: "taste-unrelated", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(8 * 24 * time.Hour),
		User: &UserSignal{Text: "今天天气不错，先看会儿比赛"},
		Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("unrelated turn: %v", err)
	}
	if len(unrelated.Memories) != 0 {
		t.Fatalf("unrelated memories = %+v, want none", unrelated.Memories)
	}
	if unrelated.MemoryRecall == nil || len(unrelated.MemoryRecall.Selected) != 0 {
		t.Fatalf("unrelated trace = %+v", unrelated.MemoryRecall)
	}
}

func TestHybridRecallVectorOnlyAndHybridRRF(t *testing.T) {
	embedder := &recallStubEmbedder{
		model: "stub-v1", enabled: true,
		vectors: map[string][]float32{
			"边路传中":   {1, 0, 0},
			"底线倒三角打法": {1, 0, 0},
			"偏好 高位压迫": {0.2, 0.98, 0},
		},
	}
	director, _ := newHybridDirector(embedder, RecallConfig{
		Enabled: true, TopK: 3, MaxPerKind: 2, MinScore: 0.15, RRFK: 60,
		VectorWeight: 0.5, LexicalWeight: 0.5, HalfLifeDays: 30, EpisodeHalfLifeDays: 60,
		LexicalMinScore: 0.15, VectorMinScore: 0.3,
	})
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	if _, err := director.Apply(ctx, Signal{
		ID: "taste-cross", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		User: &UserSignal{Text: "我更吃边路传中这一套"},
		Grounding: GroundedContent{Intent: "personal_share", FactMode: FactModeNone},
	}); err != nil {
		t.Fatalf("write taste: %v", err)
	}

	// Lexical overlap is zero ("底线倒三角打法" vs "偏好 边路传中"), but the
	// stub vectors are identical so the vector branch alone recalls it.
	vectorOnly, err := director.Apply(ctx, Signal{
		ID: "vector-only", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(24 * time.Hour),
		User: &UserSignal{Text: "底线倒三角打法"},
		Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("vector recall: %v", err)
	}
	if len(vectorOnly.Memories) != 1 || vectorOnly.MemoryRecall == nil {
		t.Fatalf("vector-only decision = %+v trace=%+v", vectorOnly.Memories, vectorOnly.MemoryRecall)
	}
	candidate, _ := memoryRecallByID(vectorOnly.MemoryRecall, vectorOnly.Memories[0].ID)
	if candidate.VectorRank != 1 || candidate.VectorScore < 0.99 || candidate.LexicalRank != 0 || candidate.Reason != "vector" {
		t.Fatalf("vector-only candidate = %+v", candidate)
	}

	// Hybrid: the same taste memory matches both branches for a query that
	// shares tokens and has similar embedding.
	hybrid, err := director.Apply(ctx, Signal{
		ID: "hybrid-turn", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(2 * 24 * time.Hour),
		User: &UserSignal{Text: "我还是喜欢看边路传中"},
		Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("hybrid recall: %v", err)
	}
	if len(hybrid.Memories) != 1 || hybrid.MemoryRecall == nil {
		t.Fatalf("hybrid decision = %+v", hybrid.Memories)
	}
	entry, _ := memoryRecallByID(hybrid.MemoryRecall, hybrid.Memories[0].ID)
	if entry.LexicalRank != 1 || entry.VectorRank != 1 || !strings.Contains(entry.Reason, "hybrid") || entry.RRFScore <= 0 || entry.Decay <= 0 || entry.FinalScore <= 0 {
		t.Fatalf("hybrid candidate = %+v", entry)
	}
	if hybrid.MemoryRecall.VectorDegraded {
		t.Fatalf("hybrid recall should not be vector degraded: %+v", hybrid.MemoryRecall)
	}
}

func TestHybridRecallCueBoostQuotaThresholdExpiryAndIsolation(t *testing.T) {
	director, _ := newHybridDirector(nil, RecallConfig{
		Enabled: true, TopK: 2, MaxPerKind: 1, MinScore: 0.15, RRFK: 60,
		VectorWeight: 0.5, LexicalWeight: 0.5, HalfLifeDays: 30, EpisodeHalfLifeDays: 60,
		LexicalMinScore: 0.15, VectorMinScore: 0.3,
	})
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)

	// Two taste memories both matching the query to exercise per-kind quota.
	for _, signal := range []Signal{
		{ID: "taste-1", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
			User: &UserSignal{Text: "我更吃高位压迫这一套"}, Grounding: GroundedContent{Intent: "personal_share", FactMode: FactModeNone}},
		{ID: "taste-2", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now.Add(time.Minute),
			User: &UserSignal{Text: "我更吃高位压迫的变体"}, Grounding: GroundedContent{Intent: "personal_share", FactMode: FactModeNone}},
		{ID: "thread-1", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
			User: &UserSignal{Text: "高位压迫轮转，下场接着聊"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone}},
	} {
		if _, err := director.Apply(ctx, signal); err != nil {
			t.Fatalf("setup %s: %v", signal.ID, err)
		}
	}

	quota, err := director.Apply(ctx, Signal{
		ID: "quota-turn", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(24 * time.Hour),
		User: &UserSignal{Text: "高位压迫又来了"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("quota turn: %v", err)
	}
	for _, memory := range quota.Memories {
		if memory.Kind == MemoryKindTasteEvidence {
			// only one taste memory due to MaxPerKind=1
			count := 0
			for _, other := range quota.Memories {
				if other.Kind == MemoryKindTasteEvidence {
					count++
				}
			}
			if count > 1 {
				t.Fatalf("taste selected %d times despite quota", count)
			}
		}
	}
	quotaTrimmed := false
	for _, candidate := range quota.MemoryRecall.Candidates {
		if candidate.TrimReason == "quota" {
			quotaTrimmed = true
		}
		if candidate.Kind == MemoryKindBoundary || candidate.Kind == MemoryKindProcedure {
			t.Fatalf("policy memory leaked into recall candidates: %+v", candidate)
		}
	}
	if !quotaTrimmed {
		t.Fatalf("expected quota trim in trace: %+v", quota.MemoryRecall)
	}

	// Explicit "还记得/上次/那场" cue boosts open threads and match episodes.
	if _, err := director.Apply(ctx, Signal{
		ID: "episode-fulltime", Kind: SignalMatchEvent, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		Episode: &MatchEpisodeInput{
			MatchID: "match-1", Phase: "fulltime", HomeTeam: "西班牙", AwayTeam: "德国", Score: "2-1",
			KeyEvents: []MatchEpisodeEvent{{EventID: "goal-1", EventType: "goal", Description: "佩德里破门"}},
		},
		Grounding: GroundedContent{Intent: "match_reaction", FactMode: FactModeDeterministic},
	}); err != nil {
		t.Fatalf("write episode: %v", err)
	}
	cueTurn, err := director.Apply(ctx, Signal{
		ID: "cue-turn", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-3", OccurredAt: now.Add(2 * 24 * time.Hour),
		User: &UserSignal{Text: "还记得上次那场西班牙的比赛吗"},
		Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("cue turn: %v", err)
	}
	episodeRecalled := false
	for _, memory := range cueTurn.Memories {
		if memory.Kind == MemoryKindMatchEpisode {
			episodeRecalled = true
			candidate, _ := memoryRecallByID(cueTurn.MemoryRecall, memory.ID)
			if candidate.CueBoost <= 0 {
				t.Fatalf("episode candidate missing cue boost: %+v", candidate)
			}
		}
	}
	if !episodeRecalled {
		t.Fatalf("cue turn did not recall match_episode: %+v trace=%+v", cueTurn.Memories, cueTurn.MemoryRecall)
	}

	// Cross-user isolation: another user's identical query recalls nothing.
	other, err := director.Apply(ctx, Signal{
		ID: "other-user", Kind: SignalUserTurn, UserID: "user-2", MatchID: "match-3", OccurredAt: now.Add(2 * 24 * time.Hour),
		User: &UserSignal{Text: "还记得上次那场西班牙的比赛吗"},
		Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("other user turn: %v", err)
	}
	if len(other.Memories) != 0 {
		t.Fatalf("cross-user memories = %+v", other.Memories)
	}

	// Old memories decay below threshold and are trimmed as below_threshold.
	oldDirector, _ := newHybridDirector(nil, RecallConfig{
		Enabled: true, TopK: 3, MaxPerKind: 1, MinScore: 0.15, RRFK: 60,
		VectorWeight: 0.5, LexicalWeight: 0.5, HalfLifeDays: 1, EpisodeHalfLifeDays: 1,
		LexicalMinScore: 0.15, VectorMinScore: 0.3,
	})
	if _, err := oldDirector.Apply(ctx, Signal{
		ID: "old-taste", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		User: &UserSignal{Text: "我更吃高位压迫这一套"}, Grounding: GroundedContent{Intent: "personal_share", FactMode: FactModeNone},
	}); err != nil {
		t.Fatalf("write old taste: %v", err)
	}
	decayed, err := oldDirector.Apply(ctx, Signal{
		ID: "old-recall", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(90 * 24 * time.Hour),
		User: &UserSignal{Text: "高位压迫"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("decayed recall: %v", err)
	}
	if len(decayed.Memories) != 0 {
		t.Fatalf("decayed memories = %+v, want none", decayed.Memories)
	}
	trimmed := false
	if decayed.MemoryRecall != nil {
		for _, candidate := range decayed.MemoryRecall.Candidates {
			if candidate.TrimReason == "below_threshold" {
				trimmed = true
			}
		}
	}
	if !trimmed {
		t.Fatalf("expected below_threshold trim, trace = %+v", decayed.MemoryRecall)
	}

	// Policy memories (boundary/procedure) never enter recall candidates.
	if _, err := director.Apply(ctx, Signal{
		ID: "boundary-write", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now.Add(3 * 24 * time.Hour),
		User: &UserSignal{Text: "别问工作细节"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	}); err != nil {
		t.Fatalf("write boundary: %v", err)
	}
	afterBoundary, err := director.Apply(ctx, Signal{
		ID: "boundary-query", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(3*24*time.Hour + time.Minute),
		User: &UserSignal{Text: "别问工作细节 高位压迫"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("boundary query: %v", err)
	}
	for _, memory := range afterBoundary.Memories {
		if memory.Kind == MemoryKindBoundary || memory.Kind == MemoryKindProcedure {
			t.Fatalf("policy memory selected: %+v", memory)
		}
	}
}

func TestHybridRecallSuppressesFactAnchoredSilenceAndControlTurns(t *testing.T) {
	director, _ := newHybridDirector(nil, DefaultRecallConfig())
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	if _, err := director.Apply(ctx, Signal{
		ID: "taste-seed", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		User: &UserSignal{Text: "我更吃高位压迫这一套"}, Grounding: GroundedContent{Intent: "personal_share", FactMode: FactModeNone},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	cases := []struct {
		name string
		signal Signal
		want string
	}{
		{
			name: "anchored fact mode",
			signal: Signal{ID: "anchored", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(time.Minute),
				User: &UserSignal{Text: "高位压迫刚才怎么回事"}, Grounding: GroundedContent{Intent: "recent_event_question", FactMode: FactModeAnchored, RequiredAnchors: []string{"佩德里"}}},
			want: "fact_mode_anchored",
		},
		{
			name: "deterministic fact mode",
			signal: Signal{ID: "deterministic", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(2 * time.Minute),
				User: &UserSignal{Text: "高位压迫"}, Grounding: GroundedContent{Intent: "match_status_question", FactMode: FactModeDeterministic}},
			want: "fact_mode_deterministic",
		},
		{
			name: "fact intent without anchors",
			signal: Signal{ID: "fact-intent", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(3 * time.Minute),
				User: &UserSignal{Text: "高位压迫"}, Grounding: GroundedContent{Intent: "match_fact_claim", FactMode: FactModeNone}},
			want: "fact_intent",
		},
		{
			name: "silence cue",
			signal: Signal{ID: "silence-cue", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(4 * time.Minute),
				User: &UserSignal{Text: "高位压迫先别说话"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone}},
			want: "silence",
		},
		{
			name: "control command",
			signal: Signal{ID: "control", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(5 * time.Minute),
				User: &UserSignal{Text: "热闹模式 高位压迫"}, Grounding: GroundedContent{Intent: "control_command", FactMode: FactModeNone}},
			want: "control_command",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decision, err := director.Apply(ctx, tc.signal)
			if err != nil {
				t.Fatalf("Apply: %v", err)
			}
			if len(decision.Memories) != 0 {
				t.Fatalf("memories = %+v, want suppressed", decision.Memories)
			}
			if decision.MemoryRecall == nil || !decision.MemoryRecall.Suppressed || decision.MemoryRecall.SuppressReason != tc.want {
				t.Fatalf("recall trace = %+v, want suppressed %q", decision.MemoryRecall, tc.want)
			}
		})
	}
}

func TestHybridRecallDegradesWhenEmbeddingAndIndexFail(t *testing.T) {
	embedder := &recallStubEmbedder{model: "stub-v1", enabled: true, fail: errors.New("embedding status 503")}
	director, _ := newHybridDirector(embedder, DefaultRecallConfig())
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	if _, err := director.Apply(ctx, Signal{
		ID: "degraded-seed", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		User: &UserSignal{Text: "我更吃高位压迫这一套"}, Grounding: GroundedContent{Intent: "personal_share", FactMode: FactModeNone},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	decision, err := director.Apply(ctx, Signal{
		ID: "degraded-recall", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(24 * time.Hour),
		User: &UserSignal{Text: "高位压迫怎么看"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if len(decision.Memories) != 1 || decision.Memories[0].Kind != MemoryKindTasteEvidence {
		t.Fatalf("degraded recall memories = %+v", decision.Memories)
	}
	if decision.MemoryRecall == nil || !decision.MemoryRecall.VectorDegraded || decision.MemoryRecall.DegradedReason == "" {
		t.Fatalf("degraded trace = %+v", decision.MemoryRecall)
	}
}

func TestHybridRecallDisabledFallsBackToLegacyRules(t *testing.T) {
	config := DefaultRecallConfig()
	config.Enabled = false
	director, _ := newHybridDirector(nil, config)
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	if _, err := director.Apply(ctx, Signal{
		ID: "legacy-seed", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		User: &UserSignal{Text: "我更吃高位压迫这一套"},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	decision, err := director.Apply(ctx, Signal{
		ID: "legacy-recall", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(24 * time.Hour),
		User: &UserSignal{Text: "这场的高位压迫你怎么看？"},
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if len(decision.Memories) != 1 {
		t.Fatalf("legacy memories = %+v", decision.Memories)
	}
	if decision.MemoryRecall == nil || decision.MemoryRecall.Enabled || decision.MemoryRecall.Strategy != "legacy_rule" {
		t.Fatalf("legacy trace = %+v", decision.MemoryRecall)
	}
}

func TestHybridRecallIsDeterministicForSameInput(t *testing.T) {
	config := DefaultRecallConfig()
	run := func() ([]string, []MemoryRecallCandidate) {
		director, _ := newHybridDirector(nil, config)
		ctx := context.Background()
		now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
		for _, signal := range []Signal{
			{ID: "det-taste", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
				User: &UserSignal{Text: "我更吃高位压迫这一套"}, Grounding: GroundedContent{Intent: "personal_share", FactMode: FactModeNone}},
			{ID: "det-thread", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
				User: &UserSignal{Text: "高位压迫轮转，下场接着聊"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone}},
		} {
			if _, err := director.Apply(ctx, signal); err != nil {
				t.Fatalf("seed: %v", err)
			}
		}
		decision, err := director.Apply(ctx, Signal{
			ID: "det-recall", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(24 * time.Hour),
			User: &UserSignal{Text: "高位压迫"}, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
		})
		if err != nil {
			t.Fatalf("recall: %v", err)
		}
		ids := make([]string, 0, len(decision.Memories))
		for _, memory := range decision.Memories {
			ids = append(ids, memory.ID)
		}
		return ids, decision.MemoryRecall.Candidates
	}
	firstIDs, firstCandidates := run()
	secondIDs, secondCandidates := run()
	if len(firstIDs) != len(secondIDs) {
		t.Fatalf("deterministic ids differ: %v vs %v", firstIDs, secondIDs)
	}
	for index := range firstIDs {
		if firstIDs[index] != secondIDs[index] {
			t.Fatalf("deterministic ids differ: %v vs %v", firstIDs, secondIDs)
		}
	}
	firstJSON, _ := json.Marshal(firstCandidates)
	secondJSON, _ := json.Marshal(secondCandidates)
	if string(firstJSON) != string(secondJSON) {
		t.Fatalf("deterministic candidates differ:\n%s\n%s", firstJSON, secondJSON)
	}
}
