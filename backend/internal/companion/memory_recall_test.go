package companion

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/llm"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/relationship"
)

type countingRealizer struct {
	calls int
	text  string
}

func (realizer *countingRealizer) Realize(context.Context, RealizationRequest) (RealizedTurn, error) {
	realizer.calls++
	return RealizedTurn{Text: realizer.text}, nil
}

func TestMatchEventPhaseBoundaryCreatesEpisodeWithoutLLM(t *testing.T) {
	store := matchstate.NewStore()
	repository := relationship.NewMemoryRepository()
	realizer := &countingRealizer{text: "嗯。"}
	agent := NewAgent(NewStoreMemoryTools(store)).
		WithDirector(relationship.NewDirector(repository)).
		WithRealizer(realizer, time.Second)
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	matchID := "match-episode-1"
	if _, _, err := store.SetConfig(matchID, matchstate.MatchConfig{HomeTeam: "西班牙", AwayTeam: "德国", Competition: "欧洲杯"}); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	goal, _, err := store.Create(matchID, matchstate.MatchEvent{
		EventType: "goal", Period: "first_half", Clock: "20:00", TeamID: "home", TeamName: "西班牙",
		PlayerName: "佩德里", Description: "佩德里禁区内破门", Intensity: 5,
		Score: matchstate.Score{Home: 1, Away: 0}, FactStatus: matchstate.FactStatusConfirmed, FactRevision: 1, Confirmed: true,
	})
	if err != nil {
		t.Fatalf("create goal: %v", err)
	}
	halftime, snapshot, err := store.Create(matchID, matchstate.MatchEvent{
		EventType: "halftime", Period: "halftime", Clock: "45:00", Description: "上半场结束",
		FactStatus: matchstate.FactStatusConfirmed, FactRevision: 2, Confirmed: true, Intensity: 3,
		Score: matchstate.Score{Home: 1, Away: 0},
	})
	if err != nil {
		t.Fatalf("create halftime: %v", err)
	}
	response, err := agent.HandleMatchEvent(ctx, MatchEventRequest{
		UserID: "user-1", Event: halftime, Snapshot: snapshot,
		OutputAllowed: false, Critical: false, Now: now,
	})
	if err != nil {
		t.Fatalf("handle halftime: %v", err)
	}
	if realizer.calls != 0 || len(response.Trace.ModelCalls) != 0 {
		t.Fatalf("phase boundary must not call LLM: realizer calls=%d modelCalls=%+v", realizer.calls, response.Trace.ModelCalls)
	}
	state, err := repository.Load(ctx, "user-1", matchID)
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	var episode *relationship.RelationshipMemory
	for index := range state.Memories {
		if state.Memories[index].Kind == relationship.MemoryKindMatchEpisode {
			episode = &state.Memories[index]
		}
	}
	if episode == nil {
		t.Fatalf("memories = %+v, want match_episode", state.Memories)
	}
	var payload relationship.MatchEpisodePayload
	if err := json.Unmarshal(episode.Payload, &payload); err != nil {
		t.Fatalf("decode episode: %v", err)
	}
	for _, want := range []string{"和你看的西班牙 1-0 德国", "半场结束", "佩德里禁区内破门"} {
		if !strings.Contains(payload.Summary, want) {
			t.Fatalf("summary %q missing %q", payload.Summary, want)
		}
	}
	if len(payload.KeyEvents) != 1 || payload.KeyEvents[0].EventID != goal.ID || payload.KeyEvents[0].FactID != goal.FactID {
		t.Fatalf("key events = %+v", payload.KeyEvents)
	}
	if payload.Competition != "欧洲杯" || payload.Phase != "halftime" {
		t.Fatalf("payload = %+v", payload)
	}

	// A revoked goal is removed deterministically through the episode fact-change path.
	revoked := goal
	revoked.FactStatus = matchstate.FactStatusRevoked
	revoked.FactRevision = 3
	revoked.RevisionOf = ""
	if err := agent.ObserveEpisodeFactChange(ctx, "user-1", revoked, now.Add(time.Minute)); err != nil {
		t.Fatalf("observe revocation: %v", err)
	}
	state, err = repository.Load(ctx, "user-1", matchID)
	if err != nil {
		t.Fatalf("reload state: %v", err)
	}
	for _, memory := range state.Memories {
		if memory.Kind != relationship.MemoryKindMatchEpisode {
			continue
		}
		var updated relationship.MatchEpisodePayload
		if err := json.Unmarshal(memory.Payload, &updated); err != nil {
			t.Fatalf("decode updated episode: %v", err)
		}
		if strings.Contains(updated.Summary, "佩德里") || len(updated.KeyEvents) != 0 {
			t.Fatalf("revoked goal still in episode: %+v", updated)
		}
	}
}

func TestAgentTraceCarriesMemoryRecallAndSuppressesFactTurns(t *testing.T) {
	store := matchstate.NewStore()
	repository := relationship.NewMemoryRepository()
	agent := NewAgent(NewStoreMemoryTools(store)).
		WithDirector(relationship.NewDirector(repository)).
		WithRealizer(fakeRealizer{text: "嗯，这套压迫确实有东西。"}, time.Second)
	ctx := context.Background()
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	if _, err := agent.HandleMessage(ctx, MessageRequest{
		SignalID: "recall-origin", MatchID: "match-1", UserID: "user-1",
		Text: "我更吃高位压迫这一套", Now: now,
	}); err != nil {
		t.Fatalf("record preference: %v", err)
	}
	recalled, err := agent.HandleMessage(ctx, MessageRequest{
		SignalID: "recall-turn", MatchID: "match-2", UserID: "user-1",
		Text: "这场高位压迫又来了", Now: now.Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("recall turn: %v", err)
	}
	if recalled.Trace.MemoryRecall == nil || len(recalled.Trace.MemoryRecall.Selected) != 1 {
		t.Fatalf("trace memoryRecall = %+v", recalled.Trace.MemoryRecall)
	}
	if recalled.Trace.RelationshipDecision == nil || len(recalled.Trace.RelationshipDecision.Memories) != 1 {
		t.Fatalf("relationship decision = %+v", recalled.Trace.RelationshipDecision)
	}
	selected := recalled.Trace.MemoryRecall.Selected[0]
	if selected.Kind != relationship.MemoryKindTasteEvidence || selected.MemoryID != recalled.Trace.RelationshipDecision.Memories[0].ID || !selected.Selected {
		t.Fatalf("selected recall candidate = %+v", selected)
	}
	traces := agent.tools.(*StoreMemoryTools).Traces()
	foundStored := false
	for _, trace := range traces {
		if trace.ID == recalled.Trace.ID && trace.MemoryRecall != nil && len(trace.MemoryRecall.Selected) == 1 {
			foundStored = true
		}
	}
	if !foundStored {
		t.Fatalf("stored traces missing memoryRecall: %+v", traces)
	}

	// Seed a match_episode too; factual turns must still suppress all semantic memories.
	if _, err := agent.director.Apply(ctx, relationship.Signal{
		ID: "episode-seed", Kind: relationship.SignalMatchEvent, UserID: "user-1", MatchID: "match-2", OccurredAt: now,
		Episode: &relationship.MatchEpisodeInput{
			MatchID: "match-2", Phase: "fulltime", HomeTeam: "西班牙", AwayTeam: "德国", Score: "2-1",
			KeyEvents: []relationship.MatchEpisodeEvent{{EventID: "goal-9", EventType: "goal", Description: "佩德里破门"}},
		},
	}); err != nil {
		t.Fatalf("seed episode: %v", err)
	}
	for _, turn := range []struct {
		id   string
		text string
	}{
		{"fact-recent", "刚才谁进球了 高位压迫"},
		{"fact-status", "现在比分多少 高位压迫"},
	} {
		response, err := agent.HandleMessage(ctx, MessageRequest{
			SignalID: turn.id, MatchID: "match-2", UserID: "user-1",
			Text: turn.text, Now: now.Add(25 * time.Hour),
		})
		if err != nil {
			t.Fatalf("%s: %v", turn.id, err)
		}
		if response.Trace.RelationshipDecision == nil {
			t.Fatalf("%s missing relationship decision", turn.id)
		}
		if len(response.Trace.RelationshipDecision.Memories) != 0 {
			t.Fatalf("%s injected semantic memories: %+v", turn.id, response.Trace.RelationshipDecision.Memories)
		}
		if response.Trace.MemoryRecall == nil || !response.Trace.MemoryRecall.Suppressed {
			t.Fatalf("%s recall trace = %+v, want suppressed", turn.id, response.Trace.MemoryRecall)
		}
	}
}

func TestLLMReplyRealizerFormatsMatchEpisodeNaturally(t *testing.T) {
	var prompt string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request llm.ChatRequest
		_ = json.NewDecoder(r.Body).Decode(&request)
		if len(request.Messages) > 1 {
			prompt = request.Messages[1].Content
		}
		_ = json.NewEncoder(w).Encode(llm.ChatResponse{Choices: []llm.Choice{{Message: llm.Message{Role: "assistant", Content: "那场确实好看。"}}}})
	}))
	defer server.Close()
	payload, err := json.Marshal(relationship.MatchEpisodePayload{
		MatchID: "match-1", Phase: "fulltime", HomeTeam: "西班牙", AwayTeam: "德国", Score: "2-1",
		Summary: "和你看的西班牙 2-1 德国，全场结束，佩德里禁区内破门",
	})
	if err != nil {
		t.Fatalf("marshal episode: %v", err)
	}
	realizer := NewLLMReplyRealizer(llm.NewClient(server.URL, "test-key", "test-model"))
	if _, err := realizer.Realize(context.Background(), RealizationRequest{
		UserInput: "还记得上次那场西班牙吗",
		Intent:    IntentSmalltalk,
		Decision: relationship.Decision{
			Actions:      []relationship.CommunicationAct{relationship.ActRecall},
			Relationship: relationship.RelationshipView{Stage: relationship.StageFamiliar},
			Speech:       &relationship.SpeechPlan{Content: relationship.ContentPolicy{Goal: "recall", MaxSentences: 2, MaxCharacters: 80}},
			Memories:     []relationship.RelationshipMemory{{Kind: relationship.MemoryKindMatchEpisode, Payload: payload}},
		},
	}); err != nil {
		t.Fatalf("Realize: %v", err)
	}
	if !strings.Contains(prompt, "可自然引用：比赛回忆和你看的西班牙 2-1 德国") {
		t.Fatalf("prompt = %q", prompt)
	}
	if strings.Contains(prompt, "memoryId") || strings.Contains(prompt, "embedding") {
		t.Fatalf("prompt exposes internal terms: %q", prompt)
	}
}
