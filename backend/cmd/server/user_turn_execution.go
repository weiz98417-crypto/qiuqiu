package main

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/conversation"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/relationship"
)

type userTurnRequest struct {
	UserID, Text, Audio, SignalID, ASRProvider, Timezone, Talkativeness string
}

type userTurnExecution struct {
	ctx        context.Context
	cancel     context.CancelFunc
	matchID    string
	scheduler  *conversation.Scheduler
	delivery   *conversation.ResponseDeliveryService
	signals    *signalDeduper
	settings   *relationship.CharacterSettings
	lookups    *scheduleLookupLifecycle
	active     *atomic.Bool
	snapshot   func() matchstate.Snapshot
	plan       func(context.Context, userTurnRequest, voiceSessionOptions) (voiceSessionResult, error)
	suppress   func(context.Context, string, time.Time) error
	resolve    func(context.Context, companion.ScheduleLookup) (companion.Response, error)
	affect     func(string) *relationship.UserAffectBias
	send       func(context.Context, interface{}) error
	observe    func(context.Context, companion.Trace, string, string) error
	decided    func(string, string)
	delivered  func(string, string, conversation.ResponseDeliveryResult)
	mu         sync.Mutex
	generation uint64
	turnCancel context.CancelFunc
}

func (execution *userTurnExecution) observeOutcome(trace companion.Trace, userID, state string) {
	cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cleanupCancel()
	_ = execution.observe(cleanupCtx, trace, userID, state)
}

func (execution *userTurnExecution) finish(generation uint64) {
	execution.mu.Lock()
	defer execution.mu.Unlock()
	if execution.generation == generation && execution.ctx.Err() == nil {
		execution.active.Store(false)
	}
}

func (execution *userTurnExecution) Close() {
	execution.cancel()
	execution.mu.Lock()
	defer execution.mu.Unlock()
	execution.generation++
	execution.active.Store(false)
}

func (execution *userTurnExecution) Submit(request userTurnRequest) bool {
	userID, text, audioB64, signalID := request.UserID, request.Text, request.Audio, request.SignalID
	if execution.ctx.Err() != nil {
		return false
	}
	if normalizedSignalID := strings.TrimSpace(signalID); normalizedSignalID != "" {
		signalKey := strings.Join([]string{userID, execution.matchID, normalizedSignalID}, "\x00")
		if !execution.signals.Claim(signalKey, time.Now()) {
			return false
		}
	}
	execution.mu.Lock()
	defer execution.mu.Unlock()
	if execution.ctx.Err() != nil {
		return false
	}
	execution.generation++
	generation := execution.generation
	if execution.turnCancel != nil {
		execution.turnCancel()
	}
	replyCtx, cancel := context.WithCancel(execution.ctx)
	execution.turnCancel = cancel
	turnGeneration := execution.lookups.BeginTurn()
	execution.active.Store(true)
	_ = execution.send(execution.ctx, map[string]interface{}{"type": "interrupt", "expression": "listening"})
	execution.scheduler.SubmitUser(func(schedulerCtx context.Context, playback conversation.Playback) {
		stop := context.AfterFunc(schedulerCtx, cancel)
		defer func() { stop(); cancel(); execution.finish(generation) }()
		if schedulerCtx.Err() != nil || replyCtx.Err() != nil {
			return
		}
		overrides := readPreferenceOverrides(replyCtx, execution.settings, userID)
		userAffect := execution.affect(userID)
		result, err := handleVoiceTurnWithFactRefresh(
			func() matchstate.Snapshot { return execution.snapshot() },
			func(turnText, turnAudio, factRefresh string) (voiceSessionResult, error) {
				if err := replyCtx.Err(); err != nil {
					return voiceSessionResult{}, err
				}
				turnRequest := request
				turnRequest.Text, turnRequest.Audio = turnText, turnAudio
				return execution.plan(replyCtx, turnRequest, voiceSessionOptions{
					ProgressiveSchedule: true, Timezone: request.Timezone, FactRefresh: factRefresh,
					Talkativeness: request.Talkativeness, Settings: overrides, UserAffect: userAffect,
				})
			},
			func(observationID string) bool {
				if err := execution.suppress(replyCtx, observationID, time.Now().UTC()); err != nil {
					log.Printf("observation in-band suppression error: %v", err)
					return false
				}
				return true
			},
			text,
			audioB64,
		)
		if err != nil {
			state := "failed"
			if errors.Is(err, context.Canceled) {
				state = "interrupted"
				execution.observeOutcome(result.Trace, userID, state)
				return
			}
			execution.observeOutcome(result.Trace, userID, state)
			log.Printf("companion voice reply error: %v", err)
			if result.ASRError != "" {
				execution.send(replyCtx, map[string]interface{}{"type": "voice_status", "state": "failed", "reason": result.ASRError})
			}
			return
		}
		if replyCtx.Err() != nil {
			execution.observeOutcome(result.Trace, userID, "interrupted")
			return
		}
		if result.ASRError != "" {
			execution.send(replyCtx, map[string]interface{}{"type": "voice_status", "state": "text_fallback", "reason": result.ASRError})
		}
		if strings.TrimSpace(result.Reply) == "" {
			execution.observeOutcome(result.Trace, userID, "skipped")
			return
		}
		execution.decided(result.Trace.ID, signalID)
		deliveryResult, deliveryErr := execution.delivery.Deliver(replyCtx, conversation.ResponseDeliveryRequest{
			Reply: result.Reply, Trace: result.Trace, Presentation: voiceWaitPresentation(result.Presentation),
			Source: "conversation", DeliveryKey: result.Trace.ID, TTL: 30 * time.Second,
			AfterText: func(context.Context) error {
				if result.ScheduleLookup == nil || replyCtx.Err() != nil {
					return nil
				}
				lookup := *result.ScheduleLookup
				lookupCtx, started := execution.lookups.Start(execution.ctx, turnGeneration, lookup.ID, lookup.ExpiresAt)
				if !started {
					return nil
				}
				go func() {
					response, resolveErr := execution.resolve(lookupCtx, lookup)
					if resolveErr != nil {
						if !errors.Is(resolveErr, context.Canceled) && !errors.Is(resolveErr, context.DeadlineExceeded) && !errors.Is(resolveErr, companion.ErrScheduleLookupExpired) {
							log.Printf("schedule lookup error: %v", resolveErr)
						}
						return
					}
					if lookupCtx.Err() != nil || !execution.lookups.IsCurrent(lookup.ID) {
						return
					}
					ttl := time.Until(lookup.ExpiresAt)
					if ttl <= 0 {
						execution.lookups.Complete(lookup.ID)
						return
					}
					execution.scheduler.SubmitProactive(lookup.ID, conversation.UrgencyNormal, ttl, func(resultCtx context.Context, resultPlayback conversation.Playback) {
						if !execution.lookups.Complete(lookup.ID) {
							return
						}
						_, err := execution.delivery.Deliver(resultCtx, conversation.ResponseDeliveryRequest{
							Reply: response.Reply, Trace: response.Trace, Presentation: response.Presentation,
							Source: "schedule_lookup", DeliveryKey: lookup.ID, TTL: ttl,
						}, resultPlayback)
						if err != nil && !errors.Is(err, context.Canceled) {
							log.Printf("schedule lookup delivery error: %v", err)
						}
					})
				}()
				return nil
			},
		}, playback)
		if deliveryErr == nil {
			execution.delivered(result.Trace.ID, signalID, deliveryResult)
		}
		if deliveryErr != nil {
			state := "failed"
			if errors.Is(deliveryErr, context.Canceled) {
				state = "interrupted"
			}
			execution.observeOutcome(result.Trace, userID, state)
			if state == "failed" {
				log.Printf("conversation response delivery error: %v", deliveryErr)
			}
		}
	})
	return true
}
