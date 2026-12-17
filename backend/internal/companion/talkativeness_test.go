package companion

import (
	"context"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/relationship"
)

func TestTalkativenessControlCommandsUpdatePersistedPreference(t *testing.T) {
	store := matchstate.NewStore()
	agent := NewAgent(NewRepositoryMemoryTools(store)).
		WithDirector(relationship.NewDirector(relationship.NewMemoryRepository()))
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)

	cases := []struct {
		text       string
		wantLevel  string
		wantReply  string
		wantChange bool
	}{
		{"你先少说一点", relationship.TalkativenessQuiet, "少说", true},
		{"少说点", relationship.TalkativenessQuiet, "少说", false},
		{"安静模式", relationship.TalkativenessQuiet, "少说", false},
		{"多说说", relationship.TalkativenessNormal, "正常", true},
		{"热闹点", relationship.TalkativenessActive, "热闹", true},
		{"多说点", relationship.TalkativenessActive, "热闹", false},
		{"正常模式", relationship.TalkativenessNormal, "正常", true},
	}
	for index, tc := range cases {
		reply, err := agent.HandleMessage(context.Background(), MessageRequest{
			SignalID: "talk-" + string(rune('a'+index)), MatchID: "match-1", UserID: "user-1",
			Text: tc.text, Now: now.Add(time.Duration(index) * time.Second),
		})
		if err != nil {
			t.Fatalf("%q: %v", tc.text, err)
		}
		if reply.Intent != IntentControlCommand {
			t.Fatalf("%q: intent = %s, want control_command", tc.text, reply.Intent)
		}
		if !strings.Contains(reply.Reply, tc.wantReply) {
			t.Fatalf("%q: reply = %q, want contains %q", tc.text, reply.Reply, tc.wantReply)
		}
		if reply.Trace.Talkativeness != tc.wantLevel {
			t.Fatalf("%q: trace talkativeness = %q, want %q", tc.text, reply.Trace.Talkativeness, tc.wantLevel)
		}
		if reply.Trace.TalkativenessChanged != tc.wantChange {
			t.Fatalf("%q: changed = %v, want %v", tc.text, reply.Trace.TalkativenessChanged, tc.wantChange)
		}
	}

	// Preference persists across matches for the same user.
	nextMatch, err := agent.HandleMessage(context.Background(), MessageRequest{
		SignalID: "talk-next-match", MatchID: "match-2", UserID: "user-1",
		Text: "在吗", Now: now.Add(30 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	if nextMatch.Trace.Talkativeness != relationship.TalkativenessNormal {
		t.Fatalf("persisted talkativeness = %q, want normal", nextMatch.Trace.Talkativeness)
	}
}

func TestTalkativenessControlDoesNotHijackTacticalRequest(t *testing.T) {
	store := matchstate.NewStore()
	agent := NewAgent(NewRepositoryMemoryTools(store)).
		WithDirector(relationship.NewDirector(relationship.NewMemoryRepository()))
	reply, err := agent.HandleMessage(context.Background(), MessageRequest{
		SignalID: "tactical-1", MatchID: "match-1", UserID: "user-1",
		Text: "多说点战术分析，他们为什么换人？", Now: time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if reply.Intent == IntentControlCommand {
		t.Fatalf("tactical question was misclassified as talkativeness control: %+v", reply)
	}
	if reply.Trace.TalkativenessChanged {
		t.Fatalf("tactical question should not change talkativeness")
	}
}

func TestQuietMatchEventTracesReasonAndPreservesCritical(t *testing.T) {
	store := matchstate.NewStore()
	agent := NewAgent(NewRepositoryMemoryTools(store)).
		WithDirector(relationship.NewDirector(relationship.NewMemoryRepository()))
	matchID := "quiet-match"
	if _, _, err := store.SetConfig(matchID, matchstate.MatchConfig{HomeTeam: "西班牙", AwayTeam: "德国"}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	if _, err := agent.SetTalkativenessPreference(context.Background(), "quiet-pref", "user-1", matchID, "set", relationship.TalkativenessQuiet, now); err != nil {
		t.Fatal(err)
	}
	shot, _, err := store.Create(matchID, matchstate.MatchEvent{
		EventType: "shot", Period: "first_half", Clock: "10:00", TeamID: "home",
		Description: "主队射门", ProactiveText: "这脚射门可惜了。",
		FactStatus: matchstate.FactStatusConfirmed, FactRevision: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	response, err := agent.HandleMatchEvent(context.Background(), MatchEventRequest{
		UserID: "user-1", Event: shot, Snapshot: store.PublicSnapshot(matchID),
		OutputAllowed: true, Critical: false, NormalCooldownSeconds: 90, Now: now.Add(time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.Reply != "" || response.Trace.Reason != "talkativeness_quiet" || response.Trace.Talkativeness != relationship.TalkativenessQuiet {
		t.Fatalf("quiet shot = reply %q reason %q level %q", response.Reply, response.Trace.Reason, response.Trace.Talkativeness)
	}

	goal, _, err := store.Create(matchID, matchstate.MatchEvent{
		EventType: "goal", Period: "first_half", Clock: "20:00", TeamID: "home",
		Description: "主队进球", Score: matchstate.Score{Home: 1}, ProactiveText: "进了！",
		FactStatus: matchstate.FactStatusConfirmed, FactRevision: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	critical, err := agent.HandleMatchEvent(context.Background(), MatchEventRequest{
		UserID: "user-1", Event: goal, Snapshot: store.PublicSnapshot(matchID),
		OutputAllowed: true, Critical: true, NormalCooldownSeconds: 90, Now: now.Add(2 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	if critical.Reply == "" {
		t.Fatalf("critical goal should still be announced in quiet mode: %+v", critical.Trace)
	}
}
