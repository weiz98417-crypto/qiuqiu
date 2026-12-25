package privacy

import (
	"context"
	"errors"
	"testing"
)

func TestRepeatedPendingDeletionKeepsJobAndDiscardsFreeText(t *testing.T) {
	store := NewMemoryStore()
	first, err := store.RequestDeletion(context.Background(), "usr_repeat", "private reason with email")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.RequestDeletion(context.Background(), "usr_repeat", "another private reason")
	if err != nil {
		t.Fatal(err)
	}
	if second.JobID != first.JobID || !second.RequestedAt.Equal(first.RequestedAt) {
		t.Fatalf("active deletion changed identity: first=%+v second=%+v", first, second)
	}
	if first.Reason != "user_request" || second.Reason != "user_request" {
		t.Fatalf("free text retained: first=%q second=%q", first.Reason, second.Reason)
	}
}

func TestDeletionCannotCompleteWithoutRequest(t *testing.T) {
	if err := NewMemoryStore().ProcessDeletion(context.Background(), "usr_unknown"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unrequested deletion error = %v", err)
	}
}
