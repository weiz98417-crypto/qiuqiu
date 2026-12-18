package relationship

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func loadEpisodePayload(t *testing.T, state StateBundle, memoryID string) MatchEpisodePayload {
	t.Helper()
	for _, memory := range state.Memories {
		if memory.ID != memoryID {
			continue
		}
		var payload MatchEpisodePayload
		if err := json.Unmarshal(memory.Payload, &payload); err != nil {
			t.Fatalf("decode episode payload: %v", err)
		}
		return payload
	}
	t.Fatalf("memory %q not found in %+v", memoryID, state.Memories)
	return MatchEpisodePayload{}
}

func TestMatchEpisodeWrittenIdempotentlyAtPhaseBoundaries(t *testing.T) {
	repository := NewMemoryRepository()
	director := NewDirector(repository).WithMatchEpisodeTTL(48 * time.Hour)
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)

	first, err := director.Apply(ctx, Signal{
		ID: "episode-half-1", Kind: SignalMatchEvent, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		Episode: &MatchEpisodeInput{
			MatchID: "match-1", Phase: "halftime", HomeTeam: "西班牙", AwayTeam: "德国", Score: "1-0",
			KeyEvents: []MatchEpisodeEvent{{EventID: "goal-1", FactID: "fact-1", FactRevision: 2, EventType: "goal", Description: "佩德里禁区内破门", PlayerName: "佩德里"}},
			UserMoments: []string{"想聊高位压迫"},
		},
		Grounding: GroundedContent{Intent: "match_reaction", FactMode: FactModeDeterministic},
	})
	if err != nil {
		t.Fatalf("halftime episode: %v", err)
	}
	if !hasEpisodeReason(first.ReasonCodes, "match_episode_memory_recorded") {
		t.Fatalf("reasons = %v", first.ReasonCodes)
	}
	state, err := repository.Load(ctx, "user-1", "match-1")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	episodes := make([]RelationshipMemory, 0)
	for _, memory := range state.Memories {
		if memory.Kind == MemoryKindMatchEpisode {
			episodes = append(episodes, memory)
		}
	}
	if len(episodes) != 1 {
		t.Fatalf("episodes = %+v, want one", episodes)
	}
	episode := episodes[0]
	if episode.Status != "active" || episode.MatchID != "match-1" || episode.ExpiresAt == nil || !episode.ExpiresAt.Equal(now.Add(48*time.Hour)) {
		t.Fatalf("episode metadata = %+v", episode)
	}
	payload := loadEpisodePayload(t, state, episode.ID)
	if payload.Phase != "halftime" || payload.HomeTeam != "西班牙" || payload.AwayTeam != "德国" || payload.Score != "1-0" || len(payload.KeyEvents) != 1 || len(payload.UserMoments) != 1 {
		t.Fatalf("payload = %+v", payload)
	}
	for _, want := range []string{"和你看的西班牙 1-0 德国", "半场结束", "佩德里禁区内破门", "你提过想聊高位压迫"} {
		if !strings.Contains(payload.Summary, want) {
			t.Fatalf("summary %q missing %q", payload.Summary, want)
		}
	}

	// Retrying/updating the same matchID+phase overwrites the same memory ID
	// without creating a duplicate episode.
	if _, err := director.Apply(ctx, Signal{
		ID: "episode-half-2", Kind: SignalMatchEvent, UserID: "user-1", MatchID: "match-1", OccurredAt: now.Add(time.Minute),
		Episode: &MatchEpisodeInput{
			MatchID: "match-1", Phase: "halftime", HomeTeam: "西班牙", AwayTeam: "德国", Score: "1-0",
			KeyEvents: []MatchEpisodeEvent{{EventID: "goal-1", EventType: "goal", Description: "佩德里禁区内破门"}},
		},
	}); err != nil {
		t.Fatalf("repeat halftime episode: %v", err)
	}
	state, _ = repository.Load(ctx, "user-1", "match-1")
	count := 0
	for _, memory := range state.Memories {
		if memory.Kind == MemoryKindMatchEpisode && memory.ID == episode.ID {
			count++
			if memory.CreatedAt != episode.CreatedAt {
				t.Fatalf("createdAt changed on upsert: %v -> %v", episode.CreatedAt, memory.CreatedAt)
			}
		}
	}
	if count != 1 {
		t.Fatalf("episode id %q count = %d, want 1", episode.ID, count)
	}

	// Fulltime is a distinct phase node and creates a second memory.
	if _, err := director.Apply(ctx, Signal{
		ID: "episode-full", Kind: SignalMatchEvent, UserID: "user-1", MatchID: "match-1", OccurredAt: now.Add(2 * time.Hour),
		Episode: &MatchEpisodeInput{
			MatchID: "match-1", Phase: "match_end", HomeTeam: "西班牙", AwayTeam: "德国", Score: "2-1",
			KeyEvents: []MatchEpisodeEvent{
				{EventID: "goal-1", EventType: "goal", Description: "佩德里禁区内破门"},
				{EventID: "goal-2", EventType: "goal", Description: "法比安助攻绝杀"},
			},
		},
	}); err != nil {
		t.Fatalf("fulltime episode: %v", err)
	}
	state, _ = repository.Load(ctx, "user-1", "match-1")
	episodeCount := 0
	for _, memory := range state.Memories {
		if memory.Kind == MemoryKindMatchEpisode {
			episodeCount++
		}
	}
	if episodeCount != 2 {
		t.Fatalf("episodes after fulltime = %d, want 2", episodeCount)
	}
}

func TestMatchEpisodeRevokedGoalRemovedFromSummary(t *testing.T) {
	repository := NewMemoryRepository()
	director := NewDirector(repository)
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)

	if _, err := director.Apply(ctx, Signal{
		ID: "episode-seed", Kind: SignalMatchEvent, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		Episode: &MatchEpisodeInput{
			MatchID: "match-1", Phase: "fulltime", HomeTeam: "西班牙", AwayTeam: "德国", Score: "1-0",
			KeyEvents: []MatchEpisodeEvent{
				{EventID: "goal-1", FactID: "fact-goal-1", FactRevision: 1, EventType: "goal", Description: "佩德里禁区内破门", PlayerName: "佩德里"},
				{EventID: "card-1", FactID: "fact-card-1", EventType: "red_card", Description: "德国后卫被红牌罚下"},
			},
		},
	}); err != nil {
		t.Fatalf("seed episode: %v", err)
	}
	state, _ := repository.Load(ctx, "user-1", "match-1")
	var memoryID string
	for _, memory := range state.Memories {
		if memory.Kind == MemoryKindMatchEpisode {
			memoryID = memory.ID
		}
	}
	if memoryID == "" {
		t.Fatal("episode memory not recorded")
	}

	revoked, err := director.Apply(ctx, Signal{
		ID: "episode-revoke-goal", Kind: SignalMatchEvent, UserID: "user-1", MatchID: "match-1", OccurredAt: now.Add(time.Minute),
		Match: &MatchSignal{
			EventID: "cancel-1", FactID: "fact-goal-1", FactStatus: "revoked",
			EventType: "goal_cancelled", RevisionOf: "goal-1", EpisodeOnly: true,
		},
		Grounding: GroundedContent{Intent: "match_reaction", FactMode: FactModeDeterministic},
	})
	if err != nil {
		t.Fatalf("revocation: %v", err)
	}
	if !hasEpisodeReason(revoked.ReasonCodes, "match_episode_event_revoked") {
		t.Fatalf("revocation reasons = %v", revoked.ReasonCodes)
	}
	state, _ = repository.Load(ctx, "user-1", "match-1")
	payload := loadEpisodePayload(t, state, memoryID)
	if len(payload.KeyEvents) != 1 || payload.KeyEvents[0].EventID != "card-1" {
		t.Fatalf("key events after revocation = %+v", payload.KeyEvents)
	}
	if strings.Contains(payload.Summary, "佩德里") || strings.Contains(payload.Summary, "破门") {
		t.Fatalf("summary still mentions revoked goal: %q", payload.Summary)
	}
	if !strings.Contains(payload.Summary, "红牌") {
		t.Fatalf("summary dropped unrelated event: %q", payload.Summary)
	}

	// Regenerating the phase node from a fresh snapshot (revoked event absent)
	// keeps the same deterministic memory without the revoked fact.
	if _, err := director.Apply(ctx, Signal{
		ID: "episode-regenerate", Kind: SignalMatchEvent, UserID: "user-1", MatchID: "match-1", OccurredAt: now.Add(2 * time.Minute),
		Episode: &MatchEpisodeInput{
			MatchID: "match-1", Phase: "fulltime", HomeTeam: "西班牙", AwayTeam: "德国", Score: "1-0",
			KeyEvents: []MatchEpisodeEvent{{EventID: "card-1", FactID: "fact-card-1", EventType: "red_card", Description: "德国后卫被红牌罚下"}},
		},
	}); err != nil {
		t.Fatalf("regenerate episode: %v", err)
	}
	state, _ = repository.Load(ctx, "user-1", "match-1")
	payload = loadEpisodePayload(t, state, memoryID)
	if strings.Contains(payload.Summary, "佩德里") {
		t.Fatalf("regenerated summary kept revoked goal: %q", payload.Summary)
	}
}

func TestMatchEpisodeExpiresAndRecallsAcrossMatches(t *testing.T) {
	repository := NewMemoryRepository()
	director := NewDirector(repository).WithMatchEpisodeTTL(time.Hour)
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	if _, err := director.Apply(ctx, Signal{
		ID: "episode-short", Kind: SignalMatchEvent, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		Episode: &MatchEpisodeInput{
			MatchID: "match-1", Phase: "fulltime", HomeTeam: "西班牙", AwayTeam: "德国", Score: "2-1",
			KeyEvents: []MatchEpisodeEvent{{EventID: "goal-1", EventType: "goal", Description: "佩德里破门"}},
		},
	}); err != nil {
		t.Fatalf("episode: %v", err)
	}

	recalled, err := director.Apply(ctx, Signal{
		ID: "episode-recall", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(30 * time.Minute),
		User: &UserSignal{Text: "还记得上次那场西班牙吗"},
		Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	found := false
	for _, memory := range recalled.Memories {
		if memory.Kind == MemoryKindMatchEpisode {
			found = true
		}
	}
	if !found {
		t.Fatalf("memories = %+v, want match_episode", recalled.Memories)
	}

	expired, err := director.Apply(ctx, Signal{
		ID: "episode-expired", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(2 * time.Hour),
		User: &UserSignal{Text: "还记得上次那场西班牙吗"},
		Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone},
	})
	if err != nil {
		t.Fatalf("expired recall: %v", err)
	}
	if len(expired.Memories) != 0 {
		t.Fatalf("expired memories = %+v, want none", expired.Memories)
	}
}

func TestMatchEpisodeUsesExplicitUserMomentsFromSameMatch(t *testing.T) {
	repository := NewMemoryRepository()
	director := NewDirector(repository)
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	if _, err := director.Apply(ctx, Signal{
		ID: "explicit-thread", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		User: &UserSignal{Text: "高位压迫轮转，下场接着聊"},
	}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	if _, err := director.Apply(ctx, Signal{
		ID: "episode-moments", Kind: SignalMatchEvent, UserID: "user-1", MatchID: "match-1", OccurredAt: now.Add(time.Minute),
		Episode: &MatchEpisodeInput{
			MatchID: "match-1", Phase: "halftime", HomeTeam: "西班牙", AwayTeam: "德国", Score: "0-0",
		},
	}); err != nil {
		t.Fatalf("episode: %v", err)
	}
	state, _ := repository.Load(ctx, "user-1", "match-1")
	for _, memory := range state.Memories {
		if memory.Kind != MemoryKindMatchEpisode {
			continue
		}
		payload := loadEpisodePayload(t, state, memory.ID)
		if len(payload.UserMoments) != 1 || payload.UserMoments[0] != "高位压迫轮转" {
			t.Fatalf("user moments = %+v, want explicit thread topic", payload.UserMoments)
		}
		return
	}
	t.Fatal("episode not recorded")
}

func hasEpisodeReason(reasons []string, wanted string) bool {
	for _, reason := range reasons {
		if reason == wanted {
			return true
		}
	}
	return false
}
