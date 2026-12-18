package companion

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"qiuqiu/internal/relationship"
)

var errStreamValidationAborted = errors.New("stream validation aborted")

type streamFailure struct {
	rule       string
	sentence   int
	err        error
	validation bool
	delivery   bool
}

func (a *Agent) realizeReplyStreaming(
	hookCtx context.Context,
	realizeCtx context.Context,
	req AgentBoundaryRequest,
	intent Intent,
	reliable string,
	decision relationship.Decision,
	trace *Trace,
	streamer StreamingReplyRealizer,
	hooks *ReplyStreamHooks,
) string {
	allowedSource := strings.Join(compactAnchors(req.Text, reliable), " ")
	validator := newRealizedValidator(req.Text, intent, decision, allowedSource)

	var buffer strings.Builder
	var cumulative strings.Builder
	sentenceIndex := 0
	revision := 0
	released := 0
	var failure *streamFailure

	releaseSentence := func(sentence string) error {
		index := sentenceIndex
		sentenceIndex++
		if err := validator.ValidateSentence(sentence); err != nil {
			failure = &streamFailure{rule: ruleID(err), sentence: index, err: err, validation: true}
			return errStreamValidationAborted
		}
		candidate := cumulative.String() + sentence
		if err := validator.ValidateCumulative(candidate); err != nil {
			failure = &streamFailure{rule: ruleID(err), sentence: index, err: err, validation: true}
			return errStreamValidationAborted
		}
		revision++
		cumulative.WriteString(sentence)
		if hooks.OnSentence != nil {
			if err := hooks.OnSentence(hookCtx, StreamedSentence{
				Index: index, Text: sentence, Cumulative: cumulative.String(), Revision: revision,
				TraceID: traceIDOf(trace), Presentation: decision.Presentation,
			}); err != nil {
				failure = &streamFailure{rule: "delivery", sentence: index, err: err, delivery: true}
				return err
			}
		}
		released++
		return nil
	}

	emit := func(delta string) error {
		if failure != nil {
			return errStreamValidationAborted
		}
		buffer.WriteString(delta)
		sentences, remainder := extractCompleteSentences(buffer.String())
		buffer.Reset()
		buffer.WriteString(remainder)
		for _, sentence := range sentences {
			if err := releaseSentence(sentence); err != nil {
				return err
			}
		}
		return nil
	}

	realized, err := streamer.RealizeStream(realizeCtx, RealizationRequest{
		UserInput: req.Text,
		Intent:    intent,
		Grounding: relationship.GroundedContent{
			Intent:          string(intent),
			ReliableText:    reliable,
			RequiredAnchors: nil,
			FactMode:        relationship.FactModeNone,
		},
		Decision:     decision,
		ReliableText: reliable,
	}, emit)
	if trace != nil && realized.Context != nil {
		trace.ContextSnapshot = realized.Context
	}
	if trace != nil && realized.ModelCall != nil {
		trace.ModelCalls = append(trace.ModelCalls, *realized.ModelCall)
	}

	if failure == nil && err == nil {
		if remainder := strings.TrimSpace(buffer.String()); remainder != "" {
			if releaseErr := releaseSentence(remainder); releaseErr != nil {
				err = releaseErr
			}
		}
	}
	if failure == nil && err == nil {
		if released == 0 || strings.TrimSpace(cumulative.String()) == "" {
			failure = &streamFailure{rule: "empty_output", sentence: 0, err: errors.New("reply realizer returned empty output")}
		} else if finalErr := validator.ValidateFinal(cumulative.String()); finalErr != nil {
			failure = &streamFailure{rule: ruleID(finalErr), sentence: maxInt(sentenceIndex-1, 0), err: finalErr, validation: true}
		}
	}
	if failure == nil && err != nil {
		rule := "upstream_error"
		if strings.Contains(err.Error(), "empty output") {
			rule = "empty_output"
		}
		failure = &streamFailure{rule: rule, sentence: sentenceIndex, err: err}
	}
	if failure != nil {
		return a.finishStreamingFailure(hookCtx, req, reliable, decision.Presentation, trace, hooks, failure, released, revision)
	}

	if trace != nil {
		trace.Reason = "relationship_plan_realized"
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{"mode": "realized", "streaming": "true"}})
	}
	finalText := strings.TrimSpace(cumulative.String())
	if hooks.OnFinal != nil {
		if finalErr := hooks.OnFinal(hookCtx, StreamedFinal{
			Text: finalText, Revision: revision + 1, Fallback: false,
			TraceID: traceIDOf(trace), Presentation: decision.Presentation,
		}); finalErr != nil && trace != nil {
			trace.Error = finalErr.Error()
		}
	}
	return finalText
}

func (a *Agent) finishStreamingFailure(
	hookCtx context.Context,
	req AgentBoundaryRequest,
	reliable string,
	presentation relationship.PresentationPlan,
	trace *Trace,
	hooks *ReplyStreamHooks,
	failure *streamFailure,
	released int,
	revision int,
) string {
	if trace != nil {
		trace.Error = strings.TrimSpace(failure.err.Error())
		resultOutcome := "fallback_before_release"
		if released > 0 {
			resultOutcome = "fallback_after_release"
		}
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{
			Name: "realize.stream_validation",
			Args: map[string]string{
				"rule": failure.rule, "sentenceIndex": strconv.Itoa(failure.sentence),
				"releasedRevisions": strconv.Itoa(released), "result": resultOutcome,
			},
		})
	}
	if released == 0 {
		if trace != nil {
			if failure.validation {
				trace.Reason = "realize_fallback_policy"
				trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{"mode": "deterministic", "fallback": "policy", "rule": failure.rule}})
			} else {
				trace.Reason = "realize_fallback_error"
				trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{"mode": "deterministic", "fallback": "realizer_error"}})
			}
		}
		return reliable
	}
	if trace != nil {
		trace.Reason = "realize_stream_fallback_after_release"
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{
			Name: "response.emit_companion_reply",
			Args: map[string]string{"mode": "deterministic", "fallback": "stream_validation", "rule": failure.rule},
		})
	}
	if hooks.OnFinal != nil {
		if finalErr := hooks.OnFinal(hookCtx, StreamedFinal{
			Text: reliable, Revision: revision + 1, Fallback: true,
			Rule: failure.rule, FailedSentenceIndex: failure.sentence,
			TraceID: traceIDOf(trace), Presentation: presentation,
		}); finalErr != nil && trace != nil {
			trace.Error = strings.TrimSpace(trace.Error + "; final revision: " + finalErr.Error())
		}
	}
	return reliable
}

func traceIDOf(trace *Trace) string {
	if trace == nil {
		return ""
	}
	return trace.ID
}

func maxInt(left, right int) int {
	if left > right {
		return left
	}
	return right
}
