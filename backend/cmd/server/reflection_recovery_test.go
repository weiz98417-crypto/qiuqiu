package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/interaction"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/memory"
	"qiuqiu/internal/privacy"
)

type reflectionRemote struct {
	mu     sync.Mutex
	blobs  []string
	failed bool
	url    string
}

func (remote *reflectionRemote) blobContents() []string {
	remote.mu.Lock()
	defer remote.mu.Unlock()
	return append([]string(nil), remote.blobs...)
}

func (remote *reflectionRemote) failProfile(failed bool) {
	remote.mu.Lock()
	defer remote.mu.Unlock()
	remote.failed = failed
}

func reflectionTestAdapter(t *testing.T) (*memory.Memobase, *reflectionRemote) {
	t.Helper()
	remote := &reflectionRemote{}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		remote.mu.Lock()
		defer remote.mu.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		if strings.Contains(request.URL.Path, "/blobs/insert/") {
			payload, _ := io.ReadAll(request.Body)
			remote.blobs = append(remote.blobs, string(payload))
		}
		if strings.Contains(request.URL.Path, "/users/profile/") {
			if remote.failed {
				writer.WriteHeader(http.StatusServiceUnavailable)
				_, _ = writer.Write([]byte(`{}`))
				return
			}
			_, _ = writer.Write([]byte(`{"errno":0,"errmsg":"success","data":{"profiles":[]}}`))
			return
		}
		_, _ = writer.Write([]byte(`{"errno":0,"errmsg":"success","data":{}}`))
	}))
	t.Cleanup(server.Close)
	remote.url = server.URL
	return memory.NewMemobase(memory.MemobaseConfig{BaseURL: server.URL, Token: "test-token"}), remote
}

func reflectionTestTurn(t *testing.T, ledger interaction.Ledger, repository matchstate.Repository, userID, matchID, signalID string, now time.Time) {
	t.Helper()
	agent := companion.NewAgent(companion.NewRepositoryMemoryTools(repository)).WithInteractionLedger(newObservingLedger(ledger, nil))
	_, err := agent.Plan(context.Background(), companion.TurnInput{Kind: companion.TurnKindUser, Message: &companion.MessageRequest{
		UserID: userID, MatchID: matchID, SignalID: signalID, Text: "我喜欢皇马，待会儿告诉你为什么，真爽", Now: now,
	}})
	if err != nil {
		t.Fatal(err)
	}
}

func reflectionTestQueue(adapter *memory.Memobase, store memory.ReflectionStore, ledger interaction.RecoveryLedger, repository matchstate.Repository, lifecycle *privacy.Service) *memory.Queue {
	options := []memory.QueueOption{memory.WithReflectionStore(store), memory.WithUserBarrier(lifecycle.WithUser)}
	options = append(options, reflectionRecoveryOptions(ledger, repository, lifecycle)...)
	return memory.NewQueue(adapter, nil, nil, options...)
}

func TestReflectionRecoveryAssemblyDiscoversIdleUserWithoutObserve(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	ledger := interaction.NewMemoryLedger()
	repository := matchstate.NewStore()
	lifecycle := privacy.NewService(privacy.NewMemoryStore())
	store := memory.NewMemoryReflectionStore()
	adapter, remote := reflectionTestAdapter(t)
	reflectionTestTurn(t, ledger, repository, "idle-user", "idle-match", "idle-signal", now.Add(-20*time.Minute))
	queue := reflectionTestQueue(adapter, store, ledger, repository, lifecycle)
	if len(remote.blobContents()) != 0 {
		t.Fatal("ledger-only planning unexpectedly called Observe")
	}
	results, err := queue.ReflectionBeat(ctx, now)
	if err != nil || len(results) != 1 || results[0].Trigger != "idle" || results[0].UserID != "idle-user" {
		t.Fatalf("idle results=%+v/%v", results, err)
	}
	if len(remote.blobContents()) == 0 {
		t.Fatal("recovered material did not reach configured memory adapter")
	}
	restarted := reflectionTestQueue(adapter, store, ledger, repository, lifecycle)
	if results, err := restarted.ReflectionBeat(ctx, now.Add(time.Minute)); err != nil || len(results) != 0 {
		t.Fatalf("restarted idle results=%+v/%v", results, err)
	}
	if audits, err := store.ReflectionAudits(ctx, "idle-user"); err != nil || len(audits) != 1 {
		t.Fatalf("idle audit=%+v/%v", audits, err)
	}
}

func TestReflectionRecoveryAssemblyRecoversPostMatchAndUsesPublicFact(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	ledger := interaction.NewMemoryLedger()
	repository := matchstate.NewStore()
	lifecycle := privacy.NewService(privacy.NewMemoryStore())
	store := memory.NewMemoryReflectionStore()
	adapter, remote := reflectionTestAdapter(t)
	if _, _, err := repository.SetConfig("ended-match", matchstate.MatchConfig{HomeTeam: "皇马", AwayTeam: "巴萨"}); err != nil {
		t.Fatal(err)
	}
	fact, snapshot, err := repository.Create("ended-match", matchstate.MatchEvent{
		Source: "operator", EventType: "goal", Period: "second_half", Clock: "88:00", TeamID: "home", TeamName: "皇马",
		Score: matchstate.Score{Home: 1}, Description: "已确认的进球事实", Visibility: "public", Confirmed: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	agent := companion.NewAgent(companion.NewRepositoryMemoryTools(repository)).WithInteractionLedger(newObservingLedger(ledger, nil))
	if _, err := agent.Plan(ctx, companion.TurnInput{Kind: companion.TurnKindMatchEvent, MatchEvent: &companion.MatchEventRequest{
		UserID: "match-user", Event: fact, Snapshot: snapshot, Now: now.Add(-time.Minute),
	}}); err != nil {
		t.Fatal(err)
	}
	queue := reflectionTestQueue(adapter, store, ledger, repository, lifecycle)
	if results, err := queue.ReflectionBeat(ctx, now); err != nil || len(results) != 0 {
		t.Fatalf("live match results=%+v/%v", results, err)
	}
	if _, _, err := repository.Create("ended-match", matchstate.MatchEvent{
		Source: "operator", EventType: "match_end", Period: "fulltime", Clock: "90:00", Score: fact.Score, Description: "终场", Visibility: "public", Confirmed: true,
	}); err != nil {
		t.Fatal(err)
	}
	restarted := reflectionTestQueue(adapter, store, ledger, repository, lifecycle)
	results, err := restarted.ReflectionBeat(ctx, now.Add(time.Minute))
	if err != nil || len(results) != 1 || results[0].Trigger != "post_match" || results[0].MatchID != "ended-match" {
		t.Fatalf("post-match restart=%+v/%v", results, err)
	}
	audits, err := store.ReflectionAudits(ctx, "match-user")
	if err != nil || len(audits) != 1 || !reflect.DeepEqual(audits[0].CitedSequences, []int64{fact.RecordedSequence}) {
		t.Fatalf("post-match citations=%+v/%v", audits, err)
	}
	if blobs := remote.blobContents(); len(blobs) != 1 || !strings.Contains(blobs[0], "已确认的进球事实") {
		t.Fatalf("projected fact=%v", blobs)
	}
	if results, err := restarted.ReflectionBeat(ctx, now.Add(2*time.Minute)); err != nil || len(results) != 0 {
		t.Fatalf("duplicate post-match=%+v/%v", results, err)
	}
}

func TestReflectionRecoveryRejectsWrongFactRevisionAndPrivateMatchEnd(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	repository := matchstate.NewStore()
	lifecycle := privacy.NewService(privacy.NewMemoryStore())
	ledger := interaction.NewMemoryLedger()
	fact, snapshot, err := repository.Create("verified-match", matchstate.MatchEvent{
		Source: "operator", EventType: "goal", Period: "second_half", Clock: "88:00", TeamID: "home", Score: matchstate.Score{Home: 1},
		Description: "公开进球", Confirmed: true, Visibility: "public",
	})
	if err != nil {
		t.Fatal(err)
	}
	agent := companion.NewAgent(companion.NewRepositoryMemoryTools(repository)).WithInteractionLedger(ledger)
	if _, err := agent.Plan(ctx, companion.TurnInput{Kind: companion.TurnKindMatchEvent, MatchEvent: &companion.MatchEventRequest{
		UserID: "verified-user", Event: fact, Snapshot: snapshot, Now: now,
	}}); err != nil {
		t.Fatal(err)
	}
	page, err := ledger.RecoveryEvents(ctx, "", 1)
	if err != nil || len(page.Events) != 1 {
		t.Fatalf("planned event=%+v/%v", page, err)
	}
	wrongRevision := page.Events[0]
	wrongRevision.ID += "-wrong-revision"
	wrongRevision.FactRevision = "999:confirmed"
	wrongRevision.OutputText = "伪造比赛事实"
	invalidLedger := interaction.NewMemoryLedger()
	if _, err := invalidLedger.Append(ctx, wrongRevision); err != nil {
		t.Fatal(err)
	}
	source := &reflectionRecovery{ledger: invalidLedger, repository: repository, lifecycle: lifecycle, pageSize: 1}
	if moments, err := source.moments(ctx); err != nil || len(moments) != 0 {
		t.Fatalf("wrong revision recovered=%+v/%v", moments, err)
	}
	if _, _, err := repository.Create("verified-match", matchstate.MatchEvent{
		Source: "operator", EventType: "match_end", Period: "fulltime", Clock: "90:00", Score: fact.Score,
		Description: "私有终场观察", Visibility: "private", FactStatus: matchstate.FactStatusProvisional,
	}); err != nil {
		t.Fatal(err)
	}
	source = &reflectionRecovery{ledger: ledger, repository: repository, lifecycle: lifecycle, pageSize: 1}
	if moments, err := source.moments(ctx); err != nil || len(moments) != 1 {
		t.Fatalf("public goal recovered=%+v/%v", moments, err)
	}
	if ended, err := source.endedMatches(ctx); err != nil || len(ended) != 0 {
		t.Fatalf("private match-end became authoritative=%v/%v", ended, err)
	}
}

type failingReflectionIngest struct {
	memory.ReflectionStore
	failed bool
}

func (store *failingReflectionIngest) AddReflectionMoment(ctx context.Context, moment memory.Moment) error {
	if !store.failed {
		store.failed = true
		return errors.New("persisted ingestion unavailable")
	}
	return store.ReflectionStore.AddReflectionMoment(ctx, moment)
}

type failingReflectionEnd struct {
	memory.ReflectionStore
	failed bool
}

func (store *failingReflectionEnd) EndReflectionMatch(ctx context.Context, matchID string, now time.Time) error {
	if !store.failed {
		store.failed = true
		return errors.New("persisted match end unavailable")
	}
	return store.ReflectionStore.EndReflectionMatch(ctx, matchID, now)
}

func TestReflectionRecoveryPageRetriesFailedMatchEndPersistence(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	ledger := interaction.NewMemoryLedger()
	repository := matchstate.NewStore()
	lifecycle := privacy.NewService(privacy.NewMemoryStore())
	reflectionTestTurn(t, ledger, repository, "ended-retry-user", "ended-retry-match", "ended-retry-signal", now.Add(-time.Minute))
	reflectionTestTurn(t, ledger, repository, "live-retry-user", "live-retry-match", "live-retry-signal", now)
	if _, _, err := repository.SetConfig("ended-retry-match", matchstate.MatchConfig{Lifecycle: matchstate.LifecycleFinished}); err != nil {
		t.Fatal(err)
	}
	store := &failingReflectionEnd{ReflectionStore: memory.NewMemoryReflectionStore()}
	recorded := &recordingRecoveryLedger{RecoveryLedger: ledger}
	source := &reflectionRecovery{ledger: recorded, repository: repository, lifecycle: lifecycle, pageSize: 1}
	adapter, _ := reflectionTestAdapter(t)
	queue := memory.NewQueue(adapter, nil, nil, memory.WithReflectionStore(store), memory.WithUserBarrier(lifecycle.WithUser),
		memory.WithReflectionSource(source.moments), memory.WithReflectionMatchSource(source.endedMatches), memory.WithReflectionSourceCommit(source.commit))
	if _, err := queue.ReflectionBeat(ctx, now); err == nil {
		t.Fatal("match end failure falsely completed page")
	}
	results, err := queue.ReflectionBeat(ctx, now.Add(time.Minute))
	if err != nil || len(results) != 1 || results[0].Trigger != "post_match" || results[0].UserID != "ended-retry-user" {
		t.Fatalf("match end retry=%+v/%v", results, err)
	}
	if len(recorded.cursors) != 2 || recorded.cursors[0] != recorded.cursors[1] {
		t.Fatalf("match end failure advanced page=%v", recorded.cursors)
	}
	for round := 0; round < 2; round++ {
		if _, err := queue.ReflectionBeat(ctx, now.Add(time.Duration(round+2)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	audits, err := store.ReflectionStore.(*memory.MemoryReflectionStore).ReflectionAudits(ctx, "ended-retry-user")
	if err != nil || len(audits) != 1 {
		t.Fatalf("replayed match end duplicated audit=%+v/%v", audits, err)
	}
}

type recordingRecoveryLedger struct {
	interaction.RecoveryLedger
	cursors []string
	limits  []int
}

type failingReflectionFacts struct {
	matchstate.Repository
	failures int
	wait     bool
}

func (repository *failingReflectionFacts) RecoveryProjection(ctx context.Context, matchID string) (matchstate.MatchConfig, []matchstate.MatchEvent, matchstate.Snapshot, error) {
	if repository.wait {
		<-ctx.Done()
		return matchstate.MatchConfig{}, nil, matchstate.Snapshot{}, ctx.Err()
	}
	if repository.failures > 0 {
		repository.failures--
		return matchstate.MatchConfig{}, nil, matchstate.Snapshot{}, errors.New("fact read unavailable")
	}
	return repository.Config(matchID), repository.PublicEvents(matchID), repository.PublicSnapshot(matchID), nil
}

func TestReflectionRecoveryRetriesFactReadFailureWithoutAdvancingPage(t *testing.T) {
	now := time.Now().UTC()
	ledger := interaction.NewMemoryLedger()
	repository := matchstate.NewStore()
	lifecycle := privacy.NewService(privacy.NewMemoryStore())
	store := memory.NewMemoryReflectionStore()
	adapter, _ := reflectionTestAdapter(t)
	reflectionTestTurn(t, ledger, repository, "fact-retry-user", "fact-retry-match", "fact-retry-signal", now.Add(-time.Minute))
	reflectionTestTurn(t, ledger, repository, "other-retry-user", "other-retry-match", "other-retry-signal", now)
	if _, _, err := repository.SetConfig("fact-retry-match", matchstate.MatchConfig{Lifecycle: matchstate.LifecycleFinished}); err != nil {
		t.Fatal(err)
	}
	recorded := &recordingRecoveryLedger{RecoveryLedger: ledger}
	facts := &failingReflectionFacts{Repository: repository, failures: 1}
	queue := reflectionTestQueue(adapter, store, recorded, facts, lifecycle)
	if _, err := queue.ReflectionBeat(context.Background(), now); err == nil {
		t.Fatal("fact read failure falsely completed page")
	}
	results, err := queue.ReflectionBeat(context.Background(), now.Add(time.Minute))
	if err != nil || len(results) != 1 || results[0].Trigger != "post_match" || results[0].UserID != "fact-retry-user" {
		t.Fatalf("fact recovery=%+v/%v", results, err)
	}
	if len(recorded.cursors) != 2 || recorded.cursors[0] != recorded.cursors[1] {
		t.Fatalf("fact failure advanced page=%v", recorded.cursors)
	}
	facts.wait = true
	canceled, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := queue.ReflectionBeat(canceled, now.Add(2*time.Minute)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("fact cancellation=%v", err)
	}
}

func (ledger *recordingRecoveryLedger) RecoveryEvents(ctx context.Context, cursor string, limit int) (interaction.Page, error) {
	ledger.cursors = append(ledger.cursors, cursor)
	ledger.limits = append(ledger.limits, limit)
	return ledger.RecoveryLedger.RecoveryEvents(ctx, cursor, limit)
}

func TestReflectionRecoveryPageAdvancesOnlyAfterGuardedIngestion(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	ledger := interaction.NewMemoryLedger()
	repository := matchstate.NewStore()
	lifecycle := privacy.NewService(privacy.NewMemoryStore())
	reflectionTestTurn(t, ledger, repository, "first-user", "match-1", "first-signal", now.Add(-20*time.Minute))
	reflectionTestTurn(t, ledger, repository, "second-user", "match-2", "second-signal", now.Add(-19*time.Minute))
	store := &failingReflectionIngest{ReflectionStore: memory.NewMemoryReflectionStore()}
	recorded := &recordingRecoveryLedger{RecoveryLedger: ledger}
	source := &reflectionRecovery{ledger: recorded, repository: repository, lifecycle: lifecycle, pageSize: 1}
	adapter, _ := reflectionTestAdapter(t)
	queue := memory.NewQueue(adapter, nil, nil, memory.WithReflectionStore(store), memory.WithUserBarrier(lifecycle.WithUser),
		memory.WithReflectionSource(source.moments), memory.WithReflectionMatchSource(source.endedMatches), memory.WithReflectionSourceCommit(source.commit))
	if _, err := queue.ReflectionBeat(ctx, now); err == nil {
		t.Fatal("ingestion failure falsely completed page")
	}
	for round := 0; round < 3; round++ {
		if _, err := queue.ReflectionBeat(ctx, now.Add(time.Duration(round+1)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if len(recorded.cursors) != 4 || recorded.cursors[0] != "" || recorded.cursors[1] != "" || recorded.cursors[2] == "" || recorded.cursors[3] != "" {
		t.Fatalf("page retry/advance/rescan cursors=%v", recorded.cursors)
	}
	if !reflect.DeepEqual(recorded.limits, []int{1, 1, 1, 1}) {
		t.Fatalf("unbounded recovery limits=%v", recorded.limits)
	}
	for _, userID := range []string{"first-user", "second-user"} {
		if audits, err := store.ReflectionStore.(*memory.MemoryReflectionStore).ReflectionAudits(ctx, userID); err != nil || len(audits) != 1 {
			t.Fatalf("page audit %s=%+v/%v", userID, audits, err)
		}
	}
}

func TestReflectionRecoveryAssemblyDoesNotReviveDeletedUser(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	ledger := interaction.NewMemoryLedger()
	repository := matchstate.NewStore()
	lifecycle := privacy.NewService(privacy.NewMemoryStore())
	store := memory.NewMemoryReflectionStore()
	adapter, remote := reflectionTestAdapter(t)
	reflectionTestTurn(t, ledger, repository, "deleted-user", "deleted-match", "deleted-signal", now.Add(-20*time.Minute))
	if _, _, err := repository.SetConfig("deleted-match", matchstate.MatchConfig{Lifecycle: matchstate.LifecycleFinished}); err != nil {
		t.Fatal(err)
	}
	source := &reflectionRecovery{ledger: ledger, repository: repository, lifecycle: lifecycle, pageSize: 1}
	projected, err := source.moments(ctx)
	if err != nil || len(projected) == 0 {
		t.Fatalf("active user projection=%+v/%v", projected, err)
	}
	if _, err := lifecycle.RequestDeletion(ctx, "deleted-user", "user_request"); err != nil {
		t.Fatal(err)
	}
	staleQueue := memory.NewQueue(adapter, nil, nil, memory.WithReflectionStore(store), memory.WithUserBarrier(lifecycle.WithUser),
		memory.WithReflectionSource(func(context.Context) ([]memory.Moment, error) { return projected, nil }), memory.WithReflectionMatchSource(source.endedMatches), memory.WithReflectionSourceCommit(source.commit))
	if results, err := staleQueue.ReflectionBeat(ctx, now); err != nil || len(results) != 0 {
		t.Fatalf("deletion between projection and ingestion=%+v/%v", results, err)
	}
	queue := reflectionTestQueue(adapter, store, ledger, repository, lifecycle)
	if results, err := queue.ReflectionBeat(ctx, now); err != nil || len(results) != 0 {
		t.Fatalf("deleted user results=%+v/%v", results, err)
	}
	if users, err := store.ReflectionUsers(ctx); err != nil || len(users) != 0 || len(remote.blobContents()) != 0 {
		t.Fatalf("deleted user restored=%v/%v blobs=%v", users, err, remote.blobContents())
	}
}

func TestPostgresReflectionRecoveryAssemblySurvivesRestart(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	repository, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	ledger, err := interaction.OpenPostgresLedger(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	records, err := memory.OpenRecords(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer records.Close()
	privacyStore, err := privacy.OpenPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer privacyStore.Close()
	lifecycle := privacy.NewService(privacyStore)
	prefix := fmt.Sprintf("reflection-assembly-%d", time.Now().UnixNano())
	userID, matchID := prefix+"-user", prefix+"-match"
	now := time.Now().UTC()
	if _, _, err := repository.SetConfig(matchID, matchstate.MatchConfig{HomeTeam: "皇马", AwayTeam: "巴萨", Lifecycle: matchstate.LifecycleScheduled}); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.SetLifecycle(matchID, matchstate.LifecycleLive); err != nil {
		t.Fatal(err)
	}
	reflectionTestTurn(t, ledger, repository, userID, matchID, prefix+"-signal", now.Add(-time.Minute))
	adapter, remote := reflectionTestAdapter(t)
	queue := reflectionTestQueue(adapter, records, ledger, repository, lifecycle)
	if _, err := queue.ReflectionBeat(ctx, now); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.SetLifecycle(matchID, matchstate.LifecycleFinished); err != nil {
		t.Fatal(err)
	}
	records.Close()
	ledger.Close()
	repository.Close()
	repository, err = matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer repository.Close()
	ledger, err = interaction.OpenPostgresLedger(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	records, err = memory.OpenRecords(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer records.Close()
	defer records.ForgetReflectionUser(ctx, userID)
	remote.failProfile(true)
	adapter = memory.NewMemobase(memory.MemobaseConfig{BaseURL: remote.url, Token: "test-token"})
	queue = reflectionTestQueue(adapter, records, ledger, repository, lifecycle)
	if _, err := queue.ReflectionBeat(ctx, now.Add(time.Minute)); err == nil {
		t.Fatal("failed adapter falsely completed reflection")
	}
	remote.failProfile(false)
	queue = reflectionTestQueue(adapter, records, ledger, repository, lifecycle)
	results, err := queue.ReflectionBeat(ctx, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, result := range results {
		found = found || (result.UserID == userID && result.MatchID == matchID && result.Trigger == "post_match")
	}
	if !found {
		t.Fatalf("persistent post-match recovery missing=%+v", results)
	}
	if audits, err := records.ReflectionAudits(ctx, userID); err != nil || len(audits) != 1 || audits[0].Trigger != "post_match" {
		t.Fatalf("persistent reflection audits=%+v/%v", audits, err)
	}
}
