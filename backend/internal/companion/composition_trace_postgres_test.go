package companion

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/matchstate"
)

// Exercise the same publication and retrieval paths used by the watch socket,
// with the real trace writer rather than its in-memory substitute.
func TestPostgresCompositionRepliesPersist(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	migrations := os.Getenv("QIUQIU_TEST_MIGRATIONS_DIR")
	if migrations == "" {
		migrations = filepath.Join("..", "..", "migrations")
	}
	store, err := matchstate.OpenPostgresStore(ctx, databaseURL, migrations)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	writer, err := OpenPostgresTraceWriter(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	id := "composition-reply-" + time.Now().UTC().Format("20060102150405.000000000")
	defer func() { _ = writer.Reset(id); _ = store.Reset(id) }()
	if _, _, err := store.SetConfig(id, matchstate.MatchConfig{HomeTeam: "西班牙", AwayTeam: "德国"}); err != nil {
		t.Fatal(err)
	}
	result, err := store.PublishComposition(ctx, id, matchstate.CompositionCommand{
		CommandID: "goal", Mode: "publish", OperatorID: "test",
		Composition: matchstate.Composition{ID: "attack", Period: "first_half", Clock: "32:15",
			Description: "亚马尔助攻莫拉塔进球，吕迪格封堵未触球，诺伊尔扑救未能阻止入网。",
			Response:    matchstate.CompositionResponse{Mode: "auto", Intensity: 5},
			Actions: []matchstate.FootballAction{
				{ID: "pass", Kind: "pass", TeamID: "home", Actors: []matchstate.Actor{{Kind: "player", State: "known", Name: "亚马尔", TeamID: "home"}}},
				{ID: "block", Kind: "block", TeamID: "away", Actors: []matchstate.Actor{{Kind: "player", State: "known", Name: "吕迪格", TeamID: "away"}}, Result: matchstate.ActionResult{Main: "未触到球"}},
				{ID: "save", Kind: "save", TeamID: "away", Actors: []matchstate.Actor{{Kind: "player", State: "known", Name: "诺伊尔", TeamID: "away"}}, Result: matchstate.ActionResult{Main: "触球但未阻止入网"}},
			},
			Outcomes: []matchstate.FormalOutcome{{ID: "goal", Kind: "goal", TeamID: "home", Ruling: "valid", Review: "none", Verification: "confirmed", Goal: &matchstate.GoalOutcome{Attribution: "normal", Scorer: matchstate.Actor{Kind: "player", State: "known", Name: "莫拉塔", TeamID: "home"}, Assist: matchstate.Assist{State: "known", Player: &matchstate.Actor{Kind: "player", State: "known", Name: "亚马尔", TeamID: "home"}}}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	agent := NewAgent(NewRepositoryMemoryTools(store).WithTraceWriter(writer).WithTurnReader(writer))
	publication := matchstate.MatchEvent{ID: result.Publication.ID, MatchID: id, EventType: "goal", FactID: result.Publication.ID, FactRevision: 1, FactStatus: matchstate.FactStatusConfirmed, Status: "active", Visibility: "public", Confirmed: true, Period: "first_half", Clock: "32:15", TeamID: "home", TeamName: "西班牙", PlayerName: "莫拉塔", Score: result.Snapshot.Score, Description: result.Composition.Description, Publication: result.Publication, Intensity: 5}
	t.Run("publication reaction", func(t *testing.T) {
		reply, err := agent.HandleMatchEvent(ctx, MatchEventRequest{UserID: id, Event: publication, Snapshot: result.Snapshot, OutputAllowed: true, Critical: true})
		if err != nil {
			t.Fatalf("goal reaction cannot be delivered: %v", err)
		}
		if reply.Reply == "" {
			t.Fatal("goal reaction is empty")
		}
	})
	t.Run("process question", func(t *testing.T) {
		reply, err := agent.HandleMessage(ctx, MessageRequest{MatchID: id, UserID: id, Text: "刚刚32分15秒西班牙第三个进球是谁进的、谁助攻？德国哪些球员做了什么防守？", SignalID: id + "-question"})
		if err != nil {
			t.Fatalf("goal answer cannot be delivered: %v", err)
		}
		for _, want := range []string{"莫拉塔", "亚马尔", "吕迪格", "诺伊尔", "封堵", "扑救"} {
			if !strings.Contains(reply.Reply, want) {
				t.Errorf("missing %s: %s", want, reply.Reply)
			}
		}
	})
	turns, err := writer.RecentTurns(ctx, id, id, 10)
	if err != nil {
		t.Fatal(err)
	}
	refs := map[string]bool{}
	for _, turn := range turns {
		if turn.Role == "qiuqiu" {
			refs[turn.EventID] = true
		}
	}
	if !refs[result.Publication.ID] || !refs["process:attack"] {
		t.Fatalf("publication and process provenance lost after persistence: %+v", refs)
	}
}
