package companion

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"qiuqiu/internal/interaction"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/memory"
	"qiuqiu/internal/relationship"
)

func TestRecoveredTurnMomentsMatchLiveObservations(t *testing.T) {
	ledger := interaction.NewMemoryLedger()
	fake := memory.NewFake()
	agent := NewAgent(NewRepositoryMemoryTools(matchstate.NewStore())).WithInteractionLedger(ledger).WithMemories(fake)
	_, err := agent.Plan(context.Background(), TurnInput{Kind: TurnKindUser, Message: &MessageRequest{SignalID: "stable-signal", UserID: "u1", MatchID: "m1", Text: "我喜欢皇马，待会儿告诉你为什么", Now: time.Now().UTC()}})
	if err != nil {
		t.Fatal(err)
	}
	page, err := ledger.RecoveryEvents(context.Background(), "", 10)
	if err != nil || len(page.Events) != 1 {
		t.Fatalf("recovery events = %+v, %v", page, err)
	}
	recovered := ReflectionMoments(page.Events[0])
	if !reflect.DeepEqual(fake.Moments(), recovered) {
		t.Fatalf("live=%+v recovered=%+v", fake.Moments(), recovered)
	}
	for _, moment := range recovered {
		if moment.ID == "" || moment.MatchID != "m1" {
			t.Fatalf("unstable moment: %+v", moment)
		}
	}
}

func TestRecoveredTurnWithoutRequestTimeMatchesLiveObservation(t *testing.T) {
	ledger := interaction.NewMemoryLedger()
	fake := memory.NewFake()
	agent := NewAgent(NewRepositoryMemoryTools(matchstate.NewStore())).WithInteractionLedger(ledger).WithMemories(fake)
	if _, err := agent.Plan(context.Background(), TurnInput{Kind: TurnKindUser, Message: &MessageRequest{UserID: "u1", MatchID: "m1", Text: "我喜欢皇马"}}); err != nil {
		t.Fatal(err)
	}
	page, err := ledger.RecoveryEvents(context.Background(), "", 10)
	if err != nil || len(page.Events) != 1 {
		t.Fatalf("recovery events = %+v, %v", page, err)
	}
	if recovered := ReflectionMoments(page.Events[0]); !reflect.DeepEqual(fake.Moments(), recovered) {
		t.Fatalf("live=%+v recovered=%+v", fake.Moments(), recovered)
	}
}

func TestRecoveredTurnPreservesStageAndSkipsFactRefresh(t *testing.T) {
	now := time.Now().UTC()
	trace := Trace{ID: stableTraceID("u1", "m1", "signal"), UserID: "u1", MatchID: "m1", Intent: IntentEmotionReaction, CreatedAt: now,
		RelationshipDecision: &relationship.Decision{Relationship: relationship.RelationshipView{Stage: relationship.StageOldBallmate}}}
	payload, err := json.Marshal(trace)
	if err != nil {
		t.Fatal(err)
	}
	event := interaction.Event{ID: trace.ID, Kind: interaction.KindTurnPlanned, UserID: "u1", MatchID: "m1", SignalID: "signal", TraceID: trace.ID, InputText: "我喜欢皇马", Source: string(TurnKindUser), CreatedAt: now, TracePayload: payload}
	want := userTurnMemoryMoments(MessageRequest{SignalID: "signal", UserID: "u1", MatchID: "m1", Text: event.InputText, Now: now}, Response{Intent: trace.Intent, Trace: trace})
	if recovered := ReflectionMoments(event); !reflect.DeepEqual(recovered, want) {
		t.Fatalf("recovered=%+v want=%+v", recovered, want)
	}
	trace.ID = stableTraceID("u1", "m1", "signal\x00fact-refresh:fact-1:2:confirmed")
	event.TraceID = trace.ID
	event.TracePayload, err = json.Marshal(trace)
	if err != nil {
		t.Fatal(err)
	}
	if recovered := ReflectionMoments(event); len(recovered) != 0 {
		t.Fatalf("fact refresh replayed user observations: %+v", recovered)
	}
}

func TestRecoveredMatchMomentsRequireMatchingFact(t *testing.T) {
	now := time.Now().UTC()
	fact := matchstate.MatchEvent{ID: "goal-1", MatchID: "m1", EventType: "goal", TeamName: "皇马", Description: "维尼修斯破门", FactRevision: 2, FactStatus: matchstate.FactStatusConfirmed, RecordedSequence: 42}
	snapshot := matchstate.Snapshot{MatchID: "m1", HomeTeam: "皇马", AwayTeam: "巴萨"}
	event := interaction.Event{ID: "turn-1", Kind: interaction.KindTurnPlanned, UserID: "u1", MatchID: "m1", SignalID: fact.ID, FactIDs: []string{fact.ID}, FactRevision: "2:confirmed", Source: string(TurnKindMatchEvent), CreatedAt: now, OutputText: "一段无法作为事实的生成回复"}
	live, ok := matchEventMemoryMoment(MatchEventRequest{UserID: "u1", Event: fact, Snapshot: snapshot, Now: now})
	if !ok {
		t.Fatal("expected goal moment")
	}
	if recovered := ReflectionMatchMoments(event, fact, snapshot); !reflect.DeepEqual(recovered, []memory.Moment{live}) {
		t.Fatalf("recovered=%+v live=%+v", recovered, live)
	}
	if recovered := ReflectionMoments(event); len(recovered) != 0 {
		t.Fatalf("user projector manufactured match moment: %+v", recovered)
	}
	for _, mutate := range []func(*interaction.Event){
		func(value *interaction.Event) { value.SignalID = "other-fact" },
		func(value *interaction.Event) { value.FactIDs = []string{"other-fact"} },
		func(value *interaction.Event) { value.FactRevision = "1:confirmed" },
		func(value *interaction.Event) { value.MatchID = "other-match" },
		func(value *interaction.Event) { value.Stale = true },
	} {
		invalid := event
		mutate(&invalid)
		if recovered := ReflectionMatchMoments(invalid, fact, snapshot); len(recovered) != 0 {
			t.Fatalf("mismatched source replayed: %+v", recovered)
		}
	}
	otherRevision := fact
	otherRevision.FactRevision++
	if next, ok := matchEventMemoryMoment(MatchEventRequest{UserID: "u1", Event: otherRevision, Snapshot: snapshot, Now: now}); !ok || next.ID == live.ID {
		t.Fatalf("distinct fact revisions share a moment id: %s", next.ID)
	}
}
