package relationship

import "strings"

const (
	TalkativenessQuiet  = "quiet"
	TalkativenessNormal = "normal"
	TalkativenessActive = "active"
)

// IsValidTalkativeness reports whether value is one of the supported levels.
func IsValidTalkativeness(value string) bool {
	switch strings.TrimSpace(strings.ToLower(value)) {
	case TalkativenessQuiet, TalkativenessNormal, TalkativenessActive:
		return true
	default:
		return false
	}
}

// NormalizeTalkativeness returns a valid level, defaulting to normal.
func NormalizeTalkativeness(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	if IsValidTalkativeness(value) {
		return value
	}
	return TalkativenessNormal
}

// nextTalkativeness applies a preference action ("set", "lower", "raise")
// and returns the resulting effective level plus a trace reason code.
func nextTalkativeness(current, action, target string) (string, string) {
	current = NormalizeTalkativeness(current)
	action = strings.TrimSpace(strings.ToLower(action))
	target = strings.TrimSpace(strings.ToLower(target))
	switch action {
	case "", "set":
		if !IsValidTalkativeness(target) {
			return current, "talkativeness_invalid_ignored"
		}
		if target == current {
			return current, "talkativeness_preference_unchanged"
		}
		return target, "talkativeness_preference_recorded"
	case "lower":
		switch current {
		case TalkativenessActive:
			return TalkativenessNormal, "talkativeness_preference_recorded"
		case TalkativenessNormal:
			return TalkativenessQuiet, "talkativeness_preference_recorded"
		default:
			return TalkativenessQuiet, "talkativeness_preference_unchanged"
		}
	case "raise":
		switch current {
		case TalkativenessQuiet:
			return TalkativenessNormal, "talkativeness_preference_recorded"
		case TalkativenessNormal:
			return TalkativenessActive, "talkativeness_preference_recorded"
		default:
			return TalkativenessActive, "talkativeness_preference_unchanged"
		}
	default:
		return current, "talkativeness_invalid_ignored"
	}
}
