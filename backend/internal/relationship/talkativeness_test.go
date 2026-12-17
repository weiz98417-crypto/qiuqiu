package relationship

import (
	"context"
	"testing"
	"time"
)

func applyTalkativenessSignal(t *testing.T, director *Director, id, userID, matchID, action, target string, now time.Time) Decision {
	t.Helper()
	decision, err := director.Apply(context.Background(), Signal{
		ID: id, Kind: SignalPreferencesUpdated, UserID: userID, MatchID: matchID,
		OccurredAt: now, ReceivedAt: now,
		Preferences: &PreferencesSignal{Action: action, Talkativeness: target},
	})
	if err != nil {
		t.Fatalf("apply preferences %s: %v", id, err)
	}
	return decision
}

func TestTalkativenessPreferenceDefaultsPersistsAndValidates(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	repo := NewMemoryRepository()
	director := NewDirector(repo)

	open, err := director.Apply(context.Background(), Signal{
		ID: "open-1", Kind: SignalSessionOpened, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if open.Relationship.Talkativeness != TalkativenessNormal {
		t.Fatalf("default talkativeness = %q, want normal", open.Relationship.Talkativeness)
	}

	if got := applyTalkativenessSignal(t, director, "pref-quiet", "user-1", "match-1", "set", TalkativenessQuiet, now.Add(time.Second)); got.Relationship.Talkativeness != TalkativenessQuiet {
		t.Fatalf("set quiet = %q", got.Relationship.Talkativeness)
	}
	// Cross-match persistence.
	other, err := director.Apply(context.Background(), Signal{
		ID: "open-2", Kind: SignalSessionOpened, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(2 * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	if other.Relationship.Talkativeness != TalkativenessQuiet {
		t.Fatalf("cross-match talkativeness = %q, want quiet", other.Relationship.Talkativeness)
	}
	if got := applyTalkativenessSignal(t, director, "pref-invalid", "user-1", "match-2", "set", "loud", now.Add(3*time.Second)); got.Relationship.Talkativeness != TalkativenessQuiet {
		t.Fatalf("invalid value changed talkativeness to %q", got.Relationship.Talkativeness)
	}
}

func TestTalkativenessLowerRaiseTransitions(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	director := NewDirector(NewMemoryRepository())

	steps := []struct {
		action, target, want string
	}{
		{"raise", "", TalkativenessActive},
		{"raise", "", TalkativenessActive},
		{"lower", "", TalkativenessNormal},
		{"lower", "", TalkativenessQuiet},
		{"lower", "", TalkativenessQuiet},
		{"set", TalkativenessActive, TalkativenessActive},
	}
	for index, step := range steps {
		got := applyTalkativenessSignal(t, director, "pref-"+string(rune('a'+index)), "user-1", "match-1", step.action, step.target, now.Add(time.Duration(index)*time.Second))
		if got.Relationship.Talkativeness != step.want {
			t.Fatalf("step %d (%s %s) = %q, want %q", index, step.action, step.target, got.Relationship.Talkativeness, step.want)
		}
	}
}

func matchEventSignal(id, userID, matchID, eventID string, now time.Time, critical, manual bool, cooldown int) Signal {
	return Signal{
		ID: id, Kind: SignalMatchEvent, UserID: userID, MatchID: matchID,
		OccurredAt: now, ReceivedAt: now,
		Match: &MatchSignal{
			EventID: eventID, EventType: "shot", OutputAllowed: true, Critical: critical,
			Manual: manual, NormalCooldownSeconds: cooldown,
		},
	}
}

func TestQuietSuppressesNonCriticalButKeepsCriticalManualAndUserTurns(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	director := NewDirector(NewMemoryRepository())
	applyTalkativenessSignal(t, director, "pref-quiet", "user-1", "match-1", "set", TalkativenessQuiet, now)

	normal, err := director.Apply(context.Background(), matchEventSignal("ev-normal", "user-1", "match-1", "ev-1", now.Add(time.Second), false, false, 90))
	if err != nil {
		t.Fatal(err)
	}
	if normal.Speech != nil || !hasReason(normal, "talkativeness_quiet") {
		t.Fatalf("quiet normal event should be silent with reason: actions=%v reasons=%v", normal.Actions, normal.ReasonCodes)
	}

	manual, err := director.Apply(context.Background(), matchEventSignal("ev-manual", "user-1", "match-1", "ev-2", now.Add(2*time.Second), false, true, 90))
	if err != nil {
		t.Fatal(err)
	}
	if manual.Speech == nil {
		t.Fatalf("manual proactive line should survive quiet mode: %+v", manual)
	}

	critical, err := director.Apply(context.Background(), matchEventSignal("ev-critical", "user-1", "match-1", "ev-3", now.Add(3*time.Second), true, false, 90))
	if err != nil {
		t.Fatal(err)
	}
	if critical.Speech == nil {
		t.Fatalf("critical event should survive quiet mode: %+v", critical)
	}

	userTurn, err := director.Apply(context.Background(), Signal{
		ID: "user-turn-1", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1",
		OccurredAt: now.Add(4 * time.Second), ReceivedAt: now.Add(4 * time.Second),
		User:      &UserSignal{Text: "现在几比几？"},
		Grounding: GroundedContent{Intent: "match_status_question", FactMode: FactModeDeterministic},
	})
	if err != nil {
		t.Fatal(err)
	}
	if userTurn.Speech == nil {
		t.Fatalf("direct user turn should always get a reply in quiet mode")
	}
}

func TestActiveShortensCooldownWithFloorAndRespectsOperatorOutputAllowed(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	director := NewDirector(NewMemoryRepository())
	applyTalkativenessSignal(t, director, "pref-active", "user-1", "match-1", "set", TalkativenessActive, now)

	first, err := director.Apply(context.Background(), matchEventSignal("ev-1", "user-1", "match-1", "ev-1", now.Add(time.Second), false, false, 90))
	if err != nil || first.Speech == nil {
		t.Fatalf("first active event: decision=%+v err=%v", first, err)
	}
	// 51s later is within 90s normal cooldown but outside active 45s cooldown.
	second, err := director.Apply(context.Background(), matchEventSignal("ev-2", "user-1", "match-1", "ev-2", now.Add(52*time.Second), false, false, 90))
	if err != nil {
		t.Fatal(err)
	}
	if second.Speech == nil {
		t.Fatalf("active cooldown should allow event after 45s: %v", second.ReasonCodes)
	}
	// Floor of 8s: event 5s later with base cooldown 10s would be 5s half=5s, floor to 8s -> suppressed.
	third, err := director.Apply(context.Background(), matchEventSignal("ev-3", "user-1", "match-1", "ev-3", now.Add(57*time.Second), false, false, 10))
	if err != nil {
		t.Fatal(err)
	}
	if third.Speech != nil {
		t.Fatalf("active cooldown floor should suppress event 5s later: %v", third.ReasonCodes)
	}

	// Operator paused/whitelist means OutputAllowed=false; active cannot override it.
	blocked := matchEventSignal("ev-blocked", "user-1", "match-1", "ev-4", now.Add(200*time.Second), false, false, 90)
	blocked.Match.OutputAllowed = false
	decision, err := director.Apply(context.Background(), blocked)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Speech != nil {
		t.Fatalf("active mode must not override OutputAllowed=false")
	}
}

func TestNormalCooldownUnchanged(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	director := NewDirector(NewMemoryRepository())
	first, err := director.Apply(context.Background(), matchEventSignal("n-1", "user-1", "match-1", "n-1", now.Add(time.Second), false, false, 90))
	if err != nil || first.Speech == nil {
		t.Fatalf("first normal event: %+v err=%v", first, err)
	}
	second, err := director.Apply(context.Background(), matchEventSignal("n-2", "user-1", "match-1", "n-2", now.Add(41*time.Second), false, false, 90))
	if err != nil {
		t.Fatal(err)
	}
	if second.Speech != nil {
		t.Fatalf("normal mode should still suppress event at 40s: %v", second.ReasonCodes)
	}
}

func hasReason(decision Decision, want string) bool {
	for _, reason := range decision.ReasonCodes {
		if reason == want {
			return true
		}
	}
	return false
}

func TestDirectorSetTalkativenessPersistsAcrossReconnectAndMatches(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	repo := NewMemoryRepository()
	first, err := NewDirector(repo).SetTalkativeness(context.Background(), "pref-set-quiet", "user-1", "match-1", "set", TalkativenessQuiet, now)
	if err != nil {
		t.Fatalf("SetTalkativeness: %v", err)
	}
	if first.Relationship.Talkativeness != TalkativenessQuiet || len(first.ReasonCodes) == 0 {
		t.Fatalf("decision = %+v", first)
	}
	// Retried signal is idempotent.
	retried, err := NewDirector(repo).SetTalkativeness(context.Background(), "pref-set-quiet", "user-1", "match-1", "set", TalkativenessQuiet, now.Add(time.Second))
	if err != nil || retried.ID != first.ID || retried.StateVersion != first.StateVersion || retried.Relationship.Talkativeness != TalkativenessQuiet {
		t.Fatalf("retried decision = %+v err=%v, want idempotent %+v", retried, err, first)
	}
	// Reconnect (new director instance against the same repository) on another match keeps the level.
	reconnected, err := NewDirector(repo).Apply(context.Background(), Signal{
		ID: "session-reconnect-1", Kind: SignalSessionOpened, UserID: "user-1", MatchID: "match-2", OccurredAt: now.Add(2 * time.Second),
	})
	if err != nil || reconnected.Relationship.Talkativeness != TalkativenessQuiet {
		t.Fatalf("reconnect decision = %+v err=%v", reconnected, err)
	}
	// Invalid level does not overwrite the persisted preference.
	if invalid, err := NewDirector(repo).SetTalkativeness(context.Background(), "pref-invalid", "user-1", "match-2", "set", "loud", now.Add(3*time.Second)); err != nil || invalid.Relationship.Talkativeness != TalkativenessQuiet {
		t.Fatalf("invalid decision = %+v err=%v", invalid, err)
	}
}
