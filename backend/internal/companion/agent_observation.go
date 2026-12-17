package companion

import (
	"context"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/observation"
	"qiuqiu/internal/relationship"
	"strings"
	"time"
)

func (a *Agent) HandleObservationFactChanged(ctx context.Context, event matchstate.MatchEvent, now time.Time) ([]ObservationResponse, error) {
	if a == nil || a.observations == nil {
		return nil, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	resolutions, err := a.observations.OnFactChanged(ctx, event)
	if err != nil {
		return nil, err
	}
	return a.observationResponses(ctx, resolutions, now, event.ID)
}

func (a *Agent) RecoverObservationFollowUps(ctx context.Context, userID, matchID string, now time.Time) ([]ObservationResponse, error) {
	recovery, ok := a.observations.(observation.ResolutionRecovery)
	if !ok {
		return nil, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	resolutions, err := recovery.PendingResolutions(ctx, userID, matchID, now)
	if err != nil {
		return nil, err
	}
	return a.observationResponses(ctx, resolutions, now, "")
}

func (a *Agent) MarkObservationResolutionDelivered(ctx context.Context, deliveryKey string, deliveredAt time.Time) error {
	recovery, ok := a.observations.(observation.ResolutionRecovery)
	if !ok {
		return nil
	}
	return recovery.MarkResolutionDelivered(ctx, deliveryKey, deliveredAt)
}

func (a *Agent) SuppressObservationFollowUp(ctx context.Context, observationID string, suppressedAt time.Time) error {
	suppressor, ok := a.observations.(observation.ResolutionSuppressor)
	if !ok {
		return nil
	}
	return suppressor.SuppressFollowUp(ctx, observationID, suppressedAt)
}

func (a *Agent) observationResponses(ctx context.Context, resolutions []observation.Resolution, now time.Time, eventID string) ([]ObservationResponse, error) {
	responses := make([]ObservationResponse, 0, len(resolutions))
	for index := range resolutions {
		resolution := resolutions[index]
		if strings.TrimSpace(resolution.ReliableText) == "" {
			continue
		}
		anchor := strings.TrimSpace(resolution.FactID)
		if anchor == "" {
			anchor = eventID
		}
		plan, err := a.Plan(ctx, TurnInput{Kind: TurnKindObservation, Observation: &ObservationInput{
			Resolution: resolution,
			EventID:    anchor,
			Now:        now,
		}})
		if err != nil {
			return responses, err
		}
		responses = append(responses, ObservationResponse{
			Resolution:   resolution,
			Reply:        plan.Reply,
			Trace:        plan.Trace,
			Presentation: plan.Presentation,
		})
	}
	return responses, nil
}

func observationPresentation(status observation.Status) relationship.PresentationPlan {
	switch status {
	case observation.StatusConfirmed:
		return relationship.PresentationPlan{Expression: "excited", Motion: "cheer", VoiceStyle: "excited", VoiceEnergy: 0.9, VoiceSpeed: 1.05, HoldMS: 1800, ReturnMode: "watching"}
	case observation.StatusContradicted:
		return relationship.PresentationPlan{Expression: "deflated", Motion: "slump", VoiceStyle: "soft", VoiceEnergy: 0.45, VoiceSpeed: 0.95, HoldMS: 1600, ReturnMode: "watching"}
	default:
		return relationship.PresentationPlan{Expression: "focus", Motion: "speak", VoiceStyle: "calm", VoiceEnergy: 0.55, VoiceSpeed: 1, HoldMS: 1200, ReturnMode: "watching"}
	}
}

func (a *Agent) recordObservation(ctx context.Context, req AgentBoundaryRequest, traceID string, claim FactClaim, trace *Trace) {
	if a.observations == nil || trace == nil {
		return
	}
	signalID := strings.TrimSpace(req.SignalID)
	if signalID == "" {
		signalID = traceID
	}
	reconcileWindow := time.Duration(0)
	if a.observationReconcileWindow != nil {
		reconcileWindow = a.observationReconcileWindow(req.MatchID, claim.EventType)
	}
	recorded, err := a.observations.Record(ctx, observation.Input{
		SignalID:        signalID,
		TraceID:         traceID,
		UserID:          req.UserID,
		MatchID:         req.MatchID,
		Kind:            claim.Kind,
		EventType:       claim.EventType,
		ClaimedTeam:     claim.ClaimedTeam,
		ClaimedPlayer:   claim.ClaimedPlayer,
		ClaimedScore:    claim.ClaimedScore,
		Certainty:       claim.Certainty,
		ReceivedAt:      trace.CreatedAt,
		ReconcileWindow: reconcileWindow,
	})
	if err != nil {
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "observation.record", Args: map[string]string{"status": "error"}})
		return
	}
	trace.Observation = &recorded
	trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "observation.record", Args: map[string]string{"status": string(recorded.Status), "observationId": recorded.ID}})
}
