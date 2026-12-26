package interaction

import (
	"encoding/json"
	"qiuqiu/internal/relationship"
	"testing"
)

func TestDecisionMemoryJSONBRoundTripDoesNotConflict(t *testing.T) {
	left := &relationship.Decision{Memories: []relationship.RelationshipMemory{{
		ID: "memory-1", Payload: json.RawMessage(`{"team": "西班牙", "large": 9007199254740993}`),
	}}}
	right := &relationship.Decision{Memories: []relationship.RelationshipMemory{{
		ID: "memory-1", Payload: json.RawMessage(`{"large":9007199254740993,"team":"西班牙"}`),
	}}}
	if !sameDecision(left, right) {
		t.Fatal("JSONB key order and whitespace caused a conflict")
	}
	right.Memories[0].Payload = json.RawMessage(`{"large":9007199254740992,"team":"西班牙"}`)
	if sameDecision(left, right) {
		t.Fatal("different memory values must still conflict without losing number precision")
	}
	if sameDecision(left, nil) {
		t.Fatal("missing decision must conflict")
	}
}
