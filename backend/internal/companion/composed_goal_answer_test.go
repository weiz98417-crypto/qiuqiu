package companion

import (
	"strings"
	"testing"

	"qiuqiu/internal/matchstate"
)

func TestComposedGoalAnswerPreservesUnknownAndCancelledResults(t *testing.T) {
	event := matchstate.MatchEvent{ID: "process:attack", EventType: "goal", Clock: "32:15", Description: "进球已取消，当前比分2比0", Publication: &matchstate.CompositionPublication{Composition: matchstate.Composition{Outcomes: []matchstate.FormalOutcome{{Kind: "goal", TeamID: "home", Ruling: "invalid", Goal: &matchstate.GoalOutcome{Scorer: matchstate.Actor{State: "known", Name: "莫拉塔"}, Assist: matchstate.Assist{State: "unknown"}}}}}}}
	question := "刚才谁进球，谁助攻，怎么防守？"
	reply, _ := answerRecentEvent(question, []matchstate.MatchEvent{event})
	if !strings.Contains(reply, "已取消") || strings.Contains(reply, "莫拉塔打进的") {
		t.Fatalf("cancelled goal revived: %s", reply)
	}
	event.Publication.Composition.Outcomes[0].Ruling = "valid"
	reply, _ = answerRecentEvent(question, []matchstate.MatchEvent{event})
	if !strings.Contains(reply, "正式助攻还待核实") || !strings.Contains(reply, "防守过程还没有明确记录") {
		t.Fatalf("unknown fields invented: %s", reply)
	}
	// A newer legacy goal must not be skipped in favour of an older process.
	latest := matchstate.MatchEvent{ID: "newer", EventType: "goal", Clock: "33:00", PlayerName: "奥尔莫"}
	reply, refs := answerRecentEvent(question, []matchstate.MatchEvent{latest, event})
	if !strings.Contains(reply, "奥尔莫") || len(refs) != 1 || refs[0] != "newer" {
		t.Fatalf("answered older goal: %s %v", reply, refs)
	}
}
