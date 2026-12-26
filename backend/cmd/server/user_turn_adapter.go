package main

import (
	"context"
	"time"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/conversation"
	"qiuqiu/internal/matchstate"
)

func (c *watchConnection) bindUserTurnScheduler(scheduler *conversation.Scheduler) {
	c.userTurnsMu.Lock()
	defer c.userTurnsMu.Unlock()
	if c.userTurns != nil && c.userTurns.scheduler != scheduler {
		c.userTurns.Close()
		c.userTurns = nil
	}
	c.scheduler = scheduler
}

func (c *watchConnection) userTurnExecutor() *userTurnExecution {
	c.userTurnsMu.Lock()
	defer c.userTurnsMu.Unlock()
	if c.userTurns != nil {
		return c.userTurns
	}
	ctx, cancel := context.WithCancel(c.connectionCtx)
	c.userTurns = &userTurnExecution{
		ctx: ctx, cancel: cancel, matchID: c.matchID, scheduler: c.scheduler, delivery: c.responseDelivery,
		signals: c.deps.submittedSignals, settings: c.deps.characterSettings,
		lookups: &c.scheduleLookups, active: &c.userTurnActive,
		snapshot: func() matchstate.Snapshot { return c.deps.matchStore.PublicSnapshot(c.matchID) },
		plan: func(ctx context.Context, request userTurnRequest, options voiceSessionOptions) (voiceSessionResult, error) {
			if request.ASRProvider != "" {
				return handleTranscribedVoiceSessionWithSignalIDOptions(ctx, c.deps.agent, nil, c.matchID, request.UserID,
					request.Text, request.ASRProvider, time.Now(), request.SignalID, options)
			}
			return handleVoiceSessionWithSignalIDOptions(ctx, c.deps.agent, c.deps.asr, nil, c.matchID,
				request.UserID, request.Text, request.Audio, time.Now(), request.SignalID, options)
		},
		suppress: c.deps.agent.SuppressObservationFollowUp,
		resolve:  c.deps.agent.ResolveScheduleLookup,
		affect:   c.userAffectBiasPayload, send: c.writer.SendJSONContext,
		observe: func(ctx context.Context, trace companion.Trace, userID, state string) error {
			if state == "skipped" {
				return observeReplyDelivery(ctx, c.deps.agent, trace, userID, c.matchID, state, time.Now().UTC())
			}
			return c.observeInferredOutcome(ctx, trace, userID, c.matchID, state, time.Now().UTC())
		},
		decided: func(traceID, signalID string) {
			anchor := c.voiceLatencyAnchor(signalID)
			c.logVoiceLatency("turn_decided", signalID, anchor)
			c.attachVoiceStages(traceID, signalID, anchor, nil)
			if c.userAffectRelay != nil {
				c.userAffectRelay.bind(signalID, traceID)
			}
		},
		delivered: func(traceID, signalID string, result conversation.ResponseDeliveryResult) {
			anchor := c.voiceLatencyAnchor(signalID)
			c.logVoiceLatency("audio_delivered", signalID, anchor)
			c.attachVoiceStages(traceID, signalID, anchor, &result)
		},
	}
	return c.userTurns
}
