package tts

import "strings"

const firstClauseMinRunes = 10

// SplitReply splits validated reply text into ordered speech segments.
// Sentence terminators end a segment; the first sentence additionally splits
// early at a comma/dunhao once it has at least 10 runes to reduce first-audio
// latency. Segments never lose non-whitespace characters or punctuation.
func SplitReply(text string) []string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	runes := []rune(trimmed)
	segments := make([]string, 0, 4)
	start := 0
	emittedEarlyClause := false
	cleanCount := 0
	for index, r := range runes {
		if !isSpaceRune(r) {
			cleanCount++
		}
		if !emittedEarlyClause && cleanCount >= firstClauseMinRunes && (r == '，' || r == ',' || r == '、') {
			segment := strings.TrimSpace(string(runes[start : index+1]))
			if segment != "" {
				segments = append(segments, segment)
				emittedEarlyClause = true
				start = index + 1
				cleanCount = 0
			}
			continue
		}
		if isSentenceTerminator(r) {
			segment := strings.TrimSpace(string(runes[start : index+1]))
			if segment != "" {
				segments = append(segments, segment)
			}
			emittedEarlyClause = true
			start = index + 1
			cleanCount = 0
		}
	}
	if start < len(runes) {
		segment := strings.TrimSpace(string(runes[start:]))
		if segment != "" {
			segments = append(segments, segment)
		}
	}
	if len(segments) == 0 {
		return nil
	}
	return segments
}

func isSentenceTerminator(r rune) bool {
	switch r {
	case '。', '！', '？', '!', '?', '；', ';', '\n':
		return true
	default:
		return false
	}
}

func isSpaceRune(r rune) bool {
	return r == ' ' || r == '\t' || r == '\r' || r == '\n'
}
