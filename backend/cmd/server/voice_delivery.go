package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"qiuqiu/internal/asr"
	"qiuqiu/internal/companion"
	"qiuqiu/internal/conversation"
	"qiuqiu/internal/interaction"
	"qiuqiu/internal/matchstate"
	log "qiuqiu/internal/observability"
	"qiuqiu/internal/relationship"
	"strings"
	"time"
)

func handleVoiceSession(ctx context.Context, agent *companion.Agent, recognizer speechRecognizer, synthesizer speechSynthesizer, matchID, userID, text, audioB64 string, now time.Time) (voiceSessionResult, error) {
	return handleVoiceSessionWithSignalID(ctx, agent, recognizer, synthesizer, matchID, userID, text, audioB64, now, "")
}

func handleVoiceSessionWithSignalID(ctx context.Context, agent *companion.Agent, recognizer speechRecognizer, synthesizer speechSynthesizer, matchID, userID, text, audioB64 string, now time.Time, signalID string) (voiceSessionResult, error) {
	return handleVoiceSessionWithSignalIDOptions(ctx, agent, recognizer, synthesizer, matchID, userID, text, audioB64, now, signalID, voiceSessionOptions{})
}

func handleVoiceSessionWithSignalIDOptions(ctx context.Context, agent *companion.Agent, recognizer speechRecognizer, synthesizer speechSynthesizer, matchID, userID, text, audioB64 string, now time.Time, signalID string, options voiceSessionOptions) (voiceSessionResult, error) {
	result := voiceSessionResult{Text: strings.TrimSpace(text)}
	voiceMeta := &companion.VoiceTraceMetadata{}
	if audioB64 != "" {
		audioBytes, err := base64.StdEncoding.DecodeString(audioB64)
		if err != nil {
			result.ASRError = "invalid audio payload"
			voiceMeta.ASRStatus = "failed"
			voiceMeta.ASRError = result.ASRError
		} else if len(audioBytes) > 0 {
			if recognizer == nil {
				result.ASRError = asr.ErrNotConfigured.Error()
				voiceMeta.ASRStatus = "failed"
				voiceMeta.ASRError = result.ASRError
			} else {
				asrResult, err := recognizer.Transcribe(ctx, pcmToWav(audioBytes), nil)
				if err != nil {
					result.ASRError = err.Error()
					voiceMeta.ASRStatus = "failed"
					voiceMeta.ASRError = result.ASRError
				} else if strings.TrimSpace(asrResult.Text) != "" {
					result.Text = strings.TrimSpace(asrResult.Text)
					voiceMeta.ASRStatus = "ok"
					voiceMeta.ASRText = result.Text
					voiceMeta.ASRProvider = asrResult.Provider
					log.Info("asr.transcribed", "matchId", matchID, "userId", userID, "provider", asrResult.Provider, "confidence", asrResult.Confidence)
				} else {
					result.ASRError = "empty voice input"
					voiceMeta.ASRStatus = "failed"
					voiceMeta.ASRError = result.ASRError
				}
			}
		}
	}
	return completeVoiceSessionWithOptions(ctx, agent, synthesizer, matchID, userID, now, signalID, result, voiceMeta, options)
}

func handleTranscribedVoiceSessionWithSignalID(ctx context.Context, agent *companion.Agent, synthesizer speechSynthesizer, matchID, userID, text, provider string, now time.Time, signalID string) (voiceSessionResult, error) {
	return handleTranscribedVoiceSessionWithSignalIDOptions(ctx, agent, synthesizer, matchID, userID, text, provider, now, signalID, voiceSessionOptions{})
}

func handleTranscribedVoiceSessionWithSignalIDOptions(ctx context.Context, agent *companion.Agent, synthesizer speechSynthesizer, matchID, userID, text, provider string, now time.Time, signalID string, options voiceSessionOptions) (voiceSessionResult, error) {
	text = strings.TrimSpace(text)
	voiceMeta := &companion.VoiceTraceMetadata{
		ASRStatus:   "ok",
		ASRText:     text,
		ASRProvider: strings.TrimSpace(provider),
	}
	return completeVoiceSessionWithOptions(
		ctx,
		agent,
		synthesizer,
		matchID,
		userID,
		now,
		signalID,
		voiceSessionResult{Text: text},
		voiceMeta,
		options,
	)
}

type voiceSessionOptions struct {
	ProgressiveSchedule bool
	Timezone            string
	FactRefresh         string
	Stream              *companion.ReplyStreamHooks
}

func completeVoiceSession(ctx context.Context, agent *companion.Agent, synthesizer speechSynthesizer, matchID, userID string, now time.Time, signalID string, result voiceSessionResult, voiceMeta *companion.VoiceTraceMetadata) (voiceSessionResult, error) {
	return completeVoiceSessionWithOptions(ctx, agent, synthesizer, matchID, userID, now, signalID, result, voiceMeta, voiceSessionOptions{})
}

func completeVoiceSessionWithOptions(ctx context.Context, agent *companion.Agent, synthesizer speechSynthesizer, matchID, userID string, now time.Time, signalID string, result voiceSessionResult, voiceMeta *companion.VoiceTraceMetadata, options voiceSessionOptions) (voiceSessionResult, error) {
	if result.Text == "" {
		if result.ASRError == "" {
			result.ASRError = "empty voice input"
		}
		return result, fmt.Errorf("no usable user text")
	}
	response, err := agent.HandleMessage(ctx, companion.MessageRequest{
		SignalID:            signalID,
		FactRefresh:         options.FactRefresh,
		MatchID:             matchID,
		UserID:              userID,
		Text:                result.Text,
		Timezone:            strings.TrimSpace(options.Timezone),
		ProgressiveSchedule: options.ProgressiveSchedule,
		Now:                 now,
		Voice:               nonEmptyVoiceMeta(voiceMeta),
		Stream:              options.Stream,
	})
	if err != nil {
		return result, err
	}
	result.Reply = response.Reply
	result.Trace = response.Trace
	result.Presentation = response.Presentation
	result.ScheduleLookup = response.ScheduleLookup
	if synthesizer != nil {
		ttsResult, err := synthesizeReply(ctx, synthesizer, result.Reply, "", result.Presentation)
		if err != nil {
			result.TTSError = err.Error()
			result.Trace.Voice = ensureVoiceMeta(result.Trace.Voice)
			result.Trace.Voice.TTSStatus = "failed"
			result.Trace.Voice.TTSError = result.TTSError
			_ = agent.RecordMediaDelivery(ctx, interaction.Event{ID: "tts:" + userID + ":" + matchID + ":" + result.Trace.ID + ":failed", Kind: interaction.KindMediaDelivery, UserID: userID, MatchID: matchID, TraceID: result.Trace.ID, DeliveryKey: result.Trace.ID, DeliveryState: "failed", Source: "tts", CreatedAt: time.Now().UTC()})
		} else {
			result.AudioData = ttsResult.AudioData
			result.AudioMIME = ttsResult.MimeType
			result.Trace.Voice = ensureVoiceMeta(result.Trace.Voice)
			result.Trace.Voice.TTSStatus = "ok"
			result.Trace.Voice.TTSMime = result.AudioMIME
			result.Trace.Voice.TTSByteCount = len(result.AudioData)
			_ = agent.RecordMediaDelivery(ctx, interaction.Event{ID: "tts:" + userID + ":" + matchID + ":" + result.Trace.ID + ":audio_ready", Kind: interaction.KindMediaDelivery, UserID: userID, MatchID: matchID, TraceID: result.Trace.ID, DeliveryKey: result.Trace.ID, MediaType: result.AudioMIME, DeliveryState: "audio_ready", Source: "tts", CreatedAt: time.Now().UTC()})
		}
	}
	return result, nil
}

func handleVoiceTurnWithFactRefresh(snapshot func() matchstate.Snapshot, generate func(text, audio, factRefresh string) (voiceSessionResult, error), suppressFollowUp func(string) bool, text, audio string) (voiceSessionResult, error) {
	before := latestCriticalFactRevisionKey(snapshot())
	result, err := generate(text, audio, "")
	if err != nil {
		return result, err
	}
	after := latestCriticalFactRevisionKey(snapshot())
	if before == after || result.Text == "" {
		return result, nil
	}
	refreshed, refreshErr := generate(result.Text, "", after)
	if refreshErr != nil {
		return result, nil
	}
	if result.Trace.Observation != nil {
		if suppressFollowUp == nil || !suppressFollowUp(result.Trace.Observation.ID) {
			return result, nil
		}
		refreshed.Trace.Observation = result.Trace.Observation
		refreshed.Trace.ToolCalls = append(refreshed.Trace.ToolCalls, companion.ToolCall{
			Name: "observation.follow_up",
			Args: map[string]string{"status": "suppressed_in_band", "observationId": result.Trace.Observation.ID},
		})
	}
	return refreshed, nil
}

func latestCriticalFactRevisionKey(snapshot matchstate.Snapshot) string {
	for _, event := range snapshot.KeyEvents {
		if proactiveUrgency(event.EventType) != conversation.UrgencyCritical {
			continue
		}
		if event.ID != "" {
			return matchstate.DeliveryKey(event)
		}
		return fmt.Sprintf("%s:%s:%s:%d:%s", event.EventType, event.Clock, event.UpdatedAt, event.FactRevision, event.FactStatus)
	}
	return ""
}

func replyContextActive(ctx context.Context) bool {
	return ctx != nil && ctx.Err() == nil
}

func proactiveUrgency(eventType string) conversation.Urgency {
	switch eventType {
	case "goal", "red_card", "penalty", "penalty_awarded", "var_check", "var_result", "goal_cancelled", "halftime", "fulltime", "match_end":
		return conversation.UrgencyCritical
	default:
		return conversation.UrgencyNormal
	}
}

func proactiveTTL(eventType string) time.Duration {
	if proactiveUrgency(eventType) == conversation.UrgencyCritical {
		return 45 * time.Second
	}
	return 12 * time.Second
}

func proactiveSchedule(decision relationship.Decision, eventType string) (conversation.Urgency, time.Duration) {
	urgency := proactiveUrgency(eventType)
	ttl := proactiveTTL(eventType)
	if decision.Speech == nil {
		return urgency, ttl
	}
	if decision.Speech.Delivery.Urgency == "critical" {
		urgency = conversation.UrgencyCritical
	} else if decision.Speech.Delivery.Urgency == "normal" {
		urgency = conversation.UrgencyNormal
	}
	if decision.Speech.Delivery.TTLSeconds > 0 {
		ttl = time.Duration(decision.Speech.Delivery.TTLSeconds) * time.Second
	}
	return urgency, ttl
}

func recordPlaybackStatus(ctx context.Context, reader companion.TraceReader, agent *companion.Agent, matchID, traceID, userID, status string) error {
	trace, err := reader.GetTrace(ctx, matchID, traceID)
	if err != nil {
		return err
	}
	if userID == "" || trace.UserID != userID {
		return fmt.Errorf("playback trace owner mismatch")
	}
	return agent.RecordMediaDelivery(ctx, interaction.Event{
		ID:   "playback:" + userID + ":" + matchID + ":" + traceID + ":" + status,
		Kind: interaction.KindPlaybackResult, UserID: userID, MatchID: matchID,
		SignalID: "delivery:" + traceID + ":" + status, TraceID: traceID, DeliveryKey: traceID, PlaybackState: status,
		Source: "client_playback", CreatedAt: time.Now().UTC(),
	})
}

func recordDisplayedReply(ctx context.Context, reader companion.TraceReader, agent *companion.Agent, matchID, traceID, userID string, now time.Time) error {
	trace, err := reader.GetTrace(ctx, matchID, traceID)
	if err != nil {
		return err
	}
	if userID == "" || trace.UserID != userID {
		return fmt.Errorf("displayed reply owner mismatch")
	}
	purpose := "user_reply"
	if trace.Input == "first_meeting" {
		purpose = "first_meeting"
	} else if trace.ObservationResolution != nil {
		purpose = "observation_resolution"
	} else if trace.Reason == "operator_event_proactive_line" || trace.Reason == "relationship_match_reaction" {
		purpose = "match_reaction"
	}
	decisionID := ""
	var usedMemoryIDs []string
	if trace.RelationshipDecision != nil {
		decisionID = trace.RelationshipDecision.ID
		usedMemoryIDs = trace.RelationshipDecision.UsedMemoryIDs
	}
	_, err = agent.Plan(ctx, companion.TurnInput{Kind: companion.TurnKindDelivery, Delivery: &companion.DeliveryInput{
		SignalID: "delivery:" + traceID + ":text", TraceID: traceID, UserID: userID, MatchID: matchID,
		DecisionID: decisionID, State: "text_delivered", Purpose: purpose,
		UsedMemoryIDs: usedMemoryIDs, Now: now,
	}})
	if err != nil {
		return err
	}
	if trace.ObservationResolution != nil {
		return agent.MarkObservationResolutionDelivered(ctx, trace.ObservationResolution.DeliveryKey, now)
	}
	return nil
}

func ensureVoiceMeta(meta *companion.VoiceTraceMetadata) *companion.VoiceTraceMetadata {
	if meta != nil {
		return meta
	}
	return &companion.VoiceTraceMetadata{}
}

func nonEmptyVoiceMeta(meta *companion.VoiceTraceMetadata) *companion.VoiceTraceMetadata {
	if meta == nil {
		return nil
	}
	if meta.ASRStatus == "" && meta.ASRText == "" && meta.ASRError == "" && meta.TTSStatus == "" && meta.TTSError == "" {
		return nil
	}
	return meta
}

func playbackTraceStatus(state string) string {
	switch state {
	case "started", "ended":
		return "ok"
	case "skipped":
		return "skipped"
	case "blocked":
		return "blocked:autoplay"
	case "interrupted":
		return "interrupted"
	default:
		return "failed:" + state
	}
}

func deliveryStateForPlayback(state string) conversation.DeliveryState {
	switch state {
	case "started":
		return conversation.DeliveryAudioStarted
	case "ended", "completed":
		return conversation.DeliveryCompleted
	case "interrupted":
		return conversation.DeliveryInterrupted
	case "skipped", "blocked":
		return conversation.DeliverySkipped
	default:
		return conversation.DeliveryFailed
	}
}

func terminalPlaybackState(state string) bool {
	switch state {
	case "ended", "completed", "interrupted", "skipped", "blocked":
		return true
	default:
		return false
	}
}

// pcmToWav wraps raw PCM 16bit 16kHz mono in a WAV header.
func pcmToWav(pcm []byte) []byte {
	return asr.PCM16ToWAV(pcm)
}
