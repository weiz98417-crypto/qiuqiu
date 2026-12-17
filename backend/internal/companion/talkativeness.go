package companion

import (
	"context"
	"fmt"
	"strings"
	"time"

	"qiuqiu/internal/relationship"
)

// classifyTalkativenessCommand recognizes explicit speech-frequency commands.
func classifyTalkativenessCommand(text string) (action, target string, ok bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", "", false
	}
	lower := strings.ToLower(trimmed)
	// Direct level selection takes precedence over lower/raise modifiers.
	switch {
	case strings.Contains(lower, "安静模式"):
		return "set", relationship.TalkativenessQuiet, true
	case strings.Contains(lower, "正常模式"):
		return "set", relationship.TalkativenessNormal, true
	case strings.Contains(lower, "活跃模式"), strings.Contains(lower, "热闹模式"):
		return "set", relationship.TalkativenessActive, true
	}
	for _, phrase := range []string{"少说", "安静", "闭嘴", "别播报", "别说太多", "小声点", "别说了", "别说", "别说话"} {
		if strings.Contains(lower, phrase) {
			return "lower", "", true
		}
	}
	for _, phrase := range []string{"多说说", "多说几句", "多聊几句", "多聊点", "热闹点", "热闹一点", "活泼点", "活泼一点", "话痨一点", "话痨点", "话唠一点", "话唠点"} {
		if strings.Contains(lower, phrase) {
			return "raise", "", true
		}
	}
	switch lower {
	case "多说点", "多说一点", "多说话", "话痨", "话唠":
		return "raise", "", true
	}
	return "", "", false
}

func talkativenessConfirmation(level string) string {
	switch relationship.NormalizeTalkativeness(level) {
	case relationship.TalkativenessQuiet:
		return "好，我会少说一点，关键变化再提醒你。"
	case relationship.TalkativenessActive:
		return "好嘞，我会更热闹一点。"
	default:
		return "行，我正常陪你看。"
	}
}

func relationshipDecisionHasReason(decision relationship.Decision, reason string) bool {
	for _, candidate := range decision.ReasonCodes {
		if candidate == reason {
			return true
		}
	}
	return false
}

// SetTalkativenessPreference updates the user's cross-match talkativeness
// preference through the relationship director and returns the decision with
// the effective level. Invalid levels are ignored by the director and return
// the current effective level.
func (a *Agent) SetTalkativenessPreference(ctx context.Context, signalID, userID, matchID, action, target string, now time.Time) (relationship.Decision, error) {
	if a == nil || a.director == nil {
		return relationship.Decision{}, fmt.Errorf("relationship director is unavailable")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	signalID = strings.TrimSpace(signalID)
	if signalID == "" {
		signalID = fmt.Sprintf("preferences:%s:%s:%d", userID, matchID, now.UnixNano())
	}
	if director, ok := a.director.(*relationship.Director); ok {
		return director.SetTalkativeness(ctx, signalID, userID, matchID, action, target, now)
	}
	return a.director.Apply(ctx, relationship.Signal{
		ID:         signalID,
		Kind:       relationship.SignalPreferencesUpdated,
		UserID:     strings.TrimSpace(userID),
		MatchID:    strings.TrimSpace(matchID),
		OccurredAt: now,
		ReceivedAt: time.Now().UTC(),
		Preferences: &relationship.PreferencesSignal{
			Action:        strings.TrimSpace(action),
			Talkativeness: strings.TrimSpace(target),
		},
	})
}
