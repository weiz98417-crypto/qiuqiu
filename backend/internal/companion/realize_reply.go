package companion

import (
	"context"
	"qiuqiu/internal/relationship"
	"strings"
)

func (a *Agent) realizeReply(ctx context.Context, req AgentBoundaryRequest, intent Intent, reliable string, anchors []string, decision relationship.Decision, trace *Trace) string {
	if a.realizer == nil {
		return reliable
	}
	if trace != nil {
		if provider, ok := a.realizer.(realizerPromptProvider); ok {
			version, hash, source := provider.PromptProvenance()
			trace.PromptVersion, trace.PromptHash, trace.PromptSource = version, hash, source
		}
	}
	realizeCtx, cancel := context.WithTimeout(ctx, a.realizeTimeout)
	defer cancel()
	factMode := relationship.FactModeNone
	if trace != nil && trace.Claim != nil {
		if trace.Claim.Status == ClaimStatusUnverified {
			factMode = relationship.FactModeUnverified
		} else {
			factMode = relationship.FactModeDeterministic
		}
	} else if len(anchors) > 0 {
		factMode = relationship.FactModeAnchored
	}
	if hooks := req.Stream; hooks != nil && hooks.OnSentence != nil && len(anchors) == 0 && factMode == relationship.FactModeNone {
		if streamer, ok := a.realizer.(StreamingReplyRealizer); ok {
			return a.realizeReplyStreaming(ctx, realizeCtx, req, intent, reliable, decision, trace, streamer, hooks)
		}
	}
	grounding := relationship.GroundedContent{
		Intent:          string(intent),
		ReliableText:    reliable,
		RequiredAnchors: append([]string(nil), anchors...),
		FactMode:        factMode,
	}
	realized, err := a.realizer.Realize(realizeCtx, RealizationRequest{
		UserInput:    req.Text,
		Intent:       intent,
		Grounding:    grounding,
		Decision:     decision,
		ReliableText: reliable,
	})
	if err == nil && trace != nil && realized.Context != nil {
		trace.ContextSnapshot = realized.Context
	}
	if trace != nil && realized.ModelCall != nil {
		trace.ModelCalls = append(trace.ModelCalls, *realized.ModelCall)
	}
	if err != nil || strings.TrimSpace(realized.Text) == "" {
		if err != nil {
			trace.Error = strings.TrimSpace(err.Error())
		}
		trace.Reason = "realize_fallback_error"
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{"mode": "deterministic", "fallback": "realizer_error"}})
		return reliable
	}
	allowedSource := strings.Join(compactAnchors(req.Text, reliable, strings.Join(anchors, " ")), " ")
	if err := validateRealizedText(realized.Text, allowedSource, decision); err != nil {
		trace.Reason = "realize_fallback_policy"
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{"mode": "deterministic", "fallback": "policy", "rule": ruleID(err)}})
		return reliable
	}
	if err := validateRealizedConversationTurn(req.Text, intent, realized.Text); err != nil {
		trace.Reason = "realize_fallback_policy"
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{"mode": "deterministic", "fallback": "policy", "rule": ruleID(err)}})
		return reliable
	}
	trace.Reason = "relationship_plan_realized"
	trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{"mode": "realized"}})
	return strings.TrimSpace(realized.Text)
}
