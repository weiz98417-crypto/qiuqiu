package tts

import (
	"regexp"
	"strings"
)

// ParalinguisticResult 拆分 LLM 回复中的副语言标签（Q12 裁决）：
//   - DisplayText：剥离 [笑]/[叹气] 等标签后的干净字幕文本；
//   - TTSText：保留 breeze-tts-2 原生识别的 [笑] 等标签供发声；
//   - ExpressionHint：提取首个命中标签对应的 Live2D 表情提示。
type ParalinguisticResult struct {
	DisplayText    string
	TTSText        string
	ExpressionHint string
}

var paralinguisticTagRe = regexp.MustCompile(`\[(笑|轻笑|叹气|开心|惊讶|小声|兴奋|难过)\]`)

var tagToExpression = map[string]string{
	"笑":  "happy",
	"轻笑": "happy",
	"开心": "happy",
	"兴奋": "happy",
	"惊讶": "surprised",
	"叹气": "sad",
	"难过": "sad",
	"小声": "shy",
}

// ParseParalinguisticTags 剥离字幕里的副语言标签并提取 Live2D 表情提示。
func ParseParalinguisticTags(raw string) ParalinguisticResult {
	hint := ""
	if m := paralinguisticTagRe.FindStringSubmatch(raw); len(m) >= 2 {
		hint = tagToExpression[m[1]]
	}
	display := strings.TrimSpace(paralinguisticTagRe.ReplaceAllString(raw, ""))
	// BreezeBlue breeze-tts-2 原生支持 [笑] 等中文行内声学标签，直接保留 TTSText
	return ParalinguisticResult{
		DisplayText:    display,
		TTSText:        strings.TrimSpace(raw),
		ExpressionHint: hint,
	}
}

// SplitForStreamingTTS 按 Q12 策略将文本切分为适合 2 路并发流式 TTS 的句子序列：
//   - 首句满 10 个有效字符后遇逗号/顿号/句号/问号/感叹号即抢跑切出，压低首包延迟；
//   - 后续句子按完整句末标点（。！？!?\n）切分，保持韵律自然连贯。
func SplitForStreamingTTS(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	runes := []rune(text)
	var out []string
	var cur []rune
	isFirst := true

	flush := func() {
		s := strings.TrimSpace(string(cur))
		if s != "" {
			out = append(out, s)
			isFirst = false
		}
		cur = cur[:0]
	}

	for _, r := range runes {
		cur = append(cur, r)
		if isTerminalPunct(r) {
			flush()
			continue
		}
		if isFirst && isCommaPunct(r) && countContentRunes(cur) >= 10 {
			flush()
		}
	}
	flush()
	return out
}

func isTerminalPunct(r rune) bool {
	switch r {
	case '。', '！', '？', '!', '?', '\n', '；', ';':
		return true
	default:
		return false
	}
}

func isCommaPunct(r rune) bool {
	switch r {
	case '，', ',', '、':
		return true
	default:
		return false
	}
}

func countContentRunes(runes []rune) int {
	n := 0
	for _, r := range runes {
		if r == ' ' || r == '\t' || r == '\n' || isTerminalPunct(r) || isCommaPunct(r) {
			continue
		}
		n++
	}
	return n
}
