package matchstate

import (
	"context"
	"encoding/json"
	"testing"
)

func TestCompositionUnknownTimeDoesNotInventMatchMinute(t *testing.T) {
	s := NewStore()
	cmd := goalCommand("unknown-time")
	raw, _ := json.Marshal(cmd)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	body["composition"].(map[string]any)["clockUnknown"] = true
	// An operator can mark a clock value brought from the main clock unverified.
	raw, _ = json.Marshal(body)
	_ = json.Unmarshal(raw, &cmd)
	result, err := s.PublishComposition(context.Background(), "m", cmd)
	if err != nil {
		t.Fatal(err)
	}
	if result.Composition.Clock != "" || len(result.Warnings) == 0 {
		t.Fatalf("unverified time must remain explicit, not 62:00: %+v", result)
	}
	if facts := s.PublicEvents("m"); len(facts) != 1 || facts[0].Clock != "" {
		t.Fatalf("invented formal fact minute: %+v", facts)
	}
	if result.Snapshot.Score.Home != 1 {
		t.Fatalf("known result at unknown minute must still count: %+v", result.Snapshot)
	}
	edit := CompositionCommand{CommandID: "verified-time", Mode: "publish", OperatorID: "director", ExpectedRevision: result.Composition.Revision, ExpectedMatchFactVersion: result.MatchFactVersion, Reason: "核对原画面时间", Composition: result.Composition}
	raw, _ = json.Marshal(edit)
	_ = json.Unmarshal(raw, &body)
	body["composition"].(map[string]any)["clockUnknown"] = false
	body["composition"].(map[string]any)["clock"] = "61:58"
	raw, _ = json.Marshal(body)
	_ = json.Unmarshal(raw, &edit)
	updated, err := s.PublishComposition(context.Background(), "m", edit)
	if err != nil || updated.Composition.Clock != "61:58" || updated.Snapshot.Score.Home != 1 || updated.Publication.ResponseMode != "facts_only" {
		t.Fatalf("time supplement repeated the goal: %+v %v", updated, err)
	}
	if facts := s.PublicEvents("m"); len(facts) != 1 || facts[0].Clock != "61:58" || facts[0].FactID != result.Composition.Outcomes[0].FactID {
		t.Fatalf("formal fact did not retain its identity and corrected minute: %+v", facts)
	}
}
