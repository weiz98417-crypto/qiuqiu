package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/conversation"
)

// progressiveTurnDelivery bridges streaming realizer callbacks (validated
// sentences + final revision) to a ProgressiveReplySession.
type progressiveTurnDelivery struct {
	mu          sync.Mutex
	ctx         context.Context
	service     *conversation.ResponseDeliveryService
	userID      string
	matchID     string
	source      string
	eventID     string
	deliveryKey string

	session   *conversation.ProgressiveReplySession
	traceID   string
	finalized bool
	result    conversation.ResponseDeliveryResult
	err       error
	discarded bool
}

func newProgressiveTurnDelivery(ctx context.Context, service *conversation.ResponseDeliveryService, userID, matchID, source, eventID, deliveryKey string) *progressiveTurnDelivery {
	return &progressiveTurnDelivery{
		ctx: ctx, service: service, userID: userID, matchID: matchID,
		source: source, eventID: eventID, deliveryKey: deliveryKey,
	}
}

func (turn *progressiveTurnDelivery) hooks() *companion.ReplyStreamHooks {
	return &companion.ReplyStreamHooks{
		OnSentence: turn.onSentence,
		OnFinal:    turn.onFinal,
	}
}

func (turn *progressiveTurnDelivery) onSentence(ctx context.Context, sentence companion.StreamedSentence) error {
	turn.mu.Lock()
	if turn.discarded || turn.finalized {
		turn.mu.Unlock()
		return errors.New("progressive delivery is no longer active")
	}
	if turn.session == nil {
		request := conversation.ResponseDeliveryRequest{
			Trace: companion.Trace{
				ID: sentence.TraceID, UserID: turn.userID, MatchID: turn.matchID,
				CreatedAt: time.Now().UTC(),
			},
			Presentation: sentence.Presentation,
			Source:       turn.source, EventID: turn.eventID, DeliveryKey: turn.deliveryKey,
			TTL: 30 * time.Second,
		}
		if request.DeliveryKey == "" {
			request.DeliveryKey = sentence.TraceID
		}
		session, err := turn.service.StartProgressive(turn.ctx, request, nil)
		if err != nil {
			turn.mu.Unlock()
			return err
		}
		turn.session = session
		turn.traceID = sentence.TraceID
	} else if sentence.TraceID != "" && turn.traceID != "" && sentence.TraceID != turn.traceID {
		turn.mu.Unlock()
		return errors.New("progressive stream trace changed")
	}
	session := turn.session
	turn.mu.Unlock()
	return session.AddSentence(ctx, sentence.Text, sentence.Cumulative)
}

func (turn *progressiveTurnDelivery) onFinal(ctx context.Context, final companion.StreamedFinal) error {
	turn.mu.Lock()
	defer turn.mu.Unlock()
	if turn.session == nil || turn.finalized || turn.discarded {
		return nil
	}
	turn.finalized = true
	var result conversation.ResponseDeliveryResult
	var err error
	if final.Fallback {
		result, err = turn.session.FailAfterRelease(ctx, final.Text, final.Rule)
	} else {
		result, err = turn.session.Complete(ctx, final.Text)
	}
	turn.result = result
	turn.err = err
	return err
}

func (turn *progressiveTurnDelivery) HasRevisions() bool {
	turn.mu.Lock()
	defer turn.mu.Unlock()
	return turn.session != nil && turn.session.HasRevisions()
}

func (turn *progressiveTurnDelivery) Suppressed() bool {
	turn.mu.Lock()
	defer turn.mu.Unlock()
	return turn.session != nil && turn.session.Suppressed()
}

func (turn *progressiveTurnDelivery) Result() (conversation.ResponseDeliveryResult, error) {
	turn.mu.Lock()
	defer turn.mu.Unlock()
	return turn.result, turn.err
}

// Discard stops any in-flight progressive session that was not finalized
// (for example when the turn was cancelled or returned an error).
func (turn *progressiveTurnDelivery) Discard() {
	if turn == nil {
		return
	}
	turn.mu.Lock()
	if turn.discarded {
		turn.mu.Unlock()
		return
	}
	turn.discarded = true
	session := turn.session
	turn.mu.Unlock()
	if session != nil {
		session.Discard()
	}
}

func updateVoiceTraceAfterDelivery(ctx context.Context, agent *companion.Agent, trace companion.Trace, result conversation.ResponseDeliveryResult) {
	if agent == nil || trace.ID == "" || trace.MatchID == "" {
		return
	}
	applyVoiceDeliveryResult(&trace, result)
	updateCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = agent.UpdateTrace(updateCtx, trace)
}
