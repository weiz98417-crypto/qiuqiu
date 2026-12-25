package main

import (
	"context"
	"errors"
	"testing"

	"qiuqiu/internal/journal"
	"qiuqiu/internal/matchstate"
)

type journalSnapshotRepository struct {
	matchstate.Repository
	err error
}

func (repository *journalSnapshotRepository) RecoveryProjection(ctx context.Context, matchID string) (matchstate.MatchConfig, []matchstate.MatchEvent, matchstate.Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return matchstate.MatchConfig{}, nil, matchstate.Snapshot{}, err
	}
	if repository.err != nil {
		return matchstate.MatchConfig{}, nil, matchstate.Snapshot{}, repository.err
	}
	return repository.Config(matchID), repository.PublicEvents(matchID), repository.PublicSnapshot(matchID), nil
}

func TestJournalRecoveryRetriesFactReadFailureAndHonorsCancellation(t *testing.T) {
	repository := &journalSnapshotRepository{Repository: matchstate.NewStore(), err: errors.New("fact read unavailable")}
	if _, _, err := repository.SetConfig("journal-recovery-match", matchstate.MatchConfig{HomeTeam: "皇马", AwayTeam: "巴萨", Kickoff: "2023-08-02T12:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repository.Create("journal-recovery-match", matchstate.MatchEvent{EventType: "goal", Period: "first_half", Clock: "12:00", TeamID: "home", Score: matchstate.Score{Home: 1}, Description: "主队进球", Confirmed: true, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	store := &journal.MemoryStore{}
	service := newJournalService(repository, nil, store, nil)
	if eligible, err := service.generatePostMatch(context.Background(), "journal-recovery-user", "journal-recovery-match"); err == nil || eligible {
		t.Fatalf("fact failure became terminal: eligible=%v err=%v", eligible, err)
	}
	repository.err = nil
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.generatePostMatch(canceled, "journal-recovery-user", "journal-recovery-match"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled fact read=%v", err)
	}
	if eligible, err := service.generatePostMatch(context.Background(), "journal-recovery-user", "journal-recovery-match"); err != nil || !eligible {
		t.Fatalf("fact retry failed: eligible=%v err=%v", eligible, err)
	}
	entries, err := store.List(context.Background(), "journal-recovery-user", 10)
	if err != nil || len(entries) != 1 {
		t.Fatalf("recovered journals=%+v err=%v", entries, err)
	}
	if entries[0].Season != "2023" {
		t.Fatalf("recovered journal season=%q", entries[0].Season)
	}
}
