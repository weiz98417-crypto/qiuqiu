package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/conversation"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/relationship"
)

func TestWebsocketDeliveryRejectsCancelledWorkBeforeWriting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sink := websocketResponseSink{writer: &wsWriter{}}
	for name, deliver := range map[string]func() error{
		"reply":  func() error { return sink.DeliverReply(ctx, conversation.ReplyDelivery{}) },
		"audio":  func() error { return sink.DeliverAudio(ctx, conversation.AudioDelivery{}) },
		"status": func() error { return sink.DeliverStatus(ctx, conversation.DeliveryStatus{}) },
	} {
		t.Run(name, func(t *testing.T) {
			if err := deliver(); !errors.Is(err, context.Canceled) {
				t.Fatalf("cancelled delivery = %v, want context.Canceled", err)
			}
		})
	}
}

func TestUserTurnPreemptionRejectsLatePlanAndPreservesCurrentActivity(t *testing.T) {
	firstStarted, secondStarted := make(chan struct{}), make(chan struct{})
	firstRelease, secondRelease := make(chan struct{}), make(chan struct{})
	outcomes := make(chan string, 4)
	sink := &collectingResponseSink{}
	execution := testUserTurnExecution(t, sink, outcomes)
	execution.plan = func(_ context.Context, request userTurnRequest, options voiceSessionOptions) (voiceSessionResult, error) {
		if !options.ProgressiveSchedule || options.Timezone != "Asia/Shanghai" || options.Talkativeness != "quiet" {
			t.Errorf("planner options = %+v", options)
		}
		if request.SignalID == "first" {
			close(firstStarted)
			<-firstRelease
		} else {
			close(secondStarted)
			<-secondRelease
		}
		return voiceSessionResult{Text: request.Text, Reply: request.SignalID, Trace: companion.Trace{ID: request.SignalID, UserID: request.UserID, MatchID: "match"}}, nil
	}
	request := userTurnRequest{UserID: "user", Text: "比分", SignalID: "first", Timezone: "Asia/Shanghai", Talkativeness: "quiet"}
	if !execution.Submit(request) {
		t.Fatal("first turn rejected")
	}
	awaitTurnSignal(t, firstStarted)
	if execution.Submit(request) {
		t.Fatal("duplicate turn accepted")
	}
	request.SignalID = "second"
	execution.Submit(request)
	awaitTurnSignal(t, secondStarted)
	close(firstRelease)
	if outcome := awaitTurnOutcome(t, outcomes); outcome != "interrupted" {
		t.Fatalf("old turn outcome = %q", outcome)
	}
	if !execution.active.Load() {
		t.Fatal("late old completion cleared the current turn's active state")
	}
	close(secondRelease)
	if outcome := awaitTurnOutcome(t, outcomes); outcome != "delivered" {
		t.Fatalf("current turn outcome = %q", outcome)
	}
	if sink.reply.Text != "second" {
		t.Fatalf("reply = %q, want current turn only", sink.reply.Text)
	}
}

func TestUserTurnConnectionCloseRejectsLatePlanAndFurtherSubmission(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	outcomes := make(chan string, 2)
	sink := &collectingResponseSink{}
	execution := testUserTurnExecution(t, sink, outcomes)
	execution.plan = func(context.Context, userTurnRequest, voiceSessionOptions) (voiceSessionResult, error) {
		close(started)
		<-release
		return voiceSessionResult{Reply: "late", Trace: companion.Trace{ID: "late"}}, nil
	}
	execution.Submit(userTurnRequest{UserID: "user", SignalID: "one"})
	awaitTurnSignal(t, started)
	execution.Close()
	close(release)
	if outcome := awaitTurnOutcome(t, outcomes); outcome != "interrupted" {
		t.Fatalf("closed connection outcome = %q", outcome)
	}
	if sink.reply.Text != "" || execution.Submit(userTurnRequest{UserID: "user", SignalID: "two"}) {
		t.Fatal("closed connection published or accepted work")
	}
}

func TestTurnQueryConnectionCloseCancelsSidecar(t *testing.T) {
	started, cancelled := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		_, _ = io.Copy(io.Discard, request.Body)
		close(started)
		<-request.Context().Done()
		close(cancelled)
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	connection := &watchConnection{connectionCtx: ctx, turnInFlight: make(chan struct{}, 1)}
	connection.turnInFlight <- struct{}{}
	go connection.forwardTurnQuery(newTurnSidecarClient(server.URL, time.Second), "utterance", "query", "比分")
	awaitTurnSignal(t, started)
	cancel()
	awaitTurnSignal(t, cancelled)
}

func TestUserTurnPreemptsBeforeSlowInterruptWrite(t *testing.T) {
	started, releasePlan := make(chan struct{}), make(chan struct{})
	writeStarted, releaseWrite := make(chan struct{}), make(chan struct{})
	outcomes := make(chan string, 4)
	execution := testUserTurnExecution(t, &collectingResponseSink{}, outcomes)
	var writes atomic.Int32
	execution.send = func(context.Context, interface{}) error {
		if writes.Add(1) == 2 {
			close(writeStarted)
			<-releaseWrite
		}
		return nil
	}
	execution.plan = func(_ context.Context, request userTurnRequest, _ voiceSessionOptions) (voiceSessionResult, error) {
		if request.SignalID == "first" {
			close(started)
			<-releasePlan
		}
		return voiceSessionResult{Reply: request.SignalID, Trace: companion.Trace{ID: request.SignalID, UserID: "user", MatchID: "match"}}, nil
	}
	execution.Submit(userTurnRequest{UserID: "user", SignalID: "first"})
	awaitTurnSignal(t, started)
	submitted := make(chan struct{})
	go func() {
		execution.Submit(userTurnRequest{UserID: "user", SignalID: "second"})
		close(submitted)
	}()
	awaitTurnSignal(t, writeStarted)
	close(releasePlan)
	outcome := awaitTurnOutcome(t, outcomes)
	close(releaseWrite)
	awaitTurnSignal(t, submitted)
	if outcome != "interrupted" {
		t.Fatalf("preemption during slow interrupt write = %q", outcome)
	}
}

func testUserTurnExecution(t *testing.T, sink conversation.ResponseSink, outcomes chan<- string) *userTurnExecution {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	scheduler := conversation.NewScheduler(ctx, conversation.Config{})
	execution := &userTurnExecution{
		ctx: ctx, cancel: cancel, matchID: "match", scheduler: scheduler,
		signals: newSignalDeduper(time.Minute, 32), lookups: &scheduleLookupLifecycle{}, active: &atomic.Bool{},
		delivery:  conversation.NewResponseDeliveryService(sink, nil, newReplyDeliveryTracker(), nil),
		snapshot:  func() matchstate.Snapshot { return matchstate.Snapshot{} },
		affect:    func(string) *relationship.UserAffectBias { return nil },
		send:      func(ctx context.Context, _ interface{}) error { return ctx.Err() },
		observe:   func(_ context.Context, _ companion.Trace, _, state string) error { outcomes <- state; return nil },
		decided:   func(string, string) {},
		delivered: func(string, string, conversation.ResponseDeliveryResult) { outcomes <- "delivered" },
	}
	t.Cleanup(func() { execution.Close(); scheduler.Close() })
	return execution
}

func awaitTurnSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(3 * time.Second):
		t.Fatal("turn did not start")
	}
}

func awaitTurnOutcome(t *testing.T, outcomes <-chan string) string {
	t.Helper()
	select {
	case outcome := <-outcomes:
		return outcome
	case <-time.After(3 * time.Second):
		t.Fatal("turn did not finish")
		return ""
	}
}
