package speech

import (
	"strings"
	"unicode"
)

// BackchannelMaxDurationMS 是 Q19 裁决的附和音时长上限：
// 短于 400ms 且转写仅命中附和词表时，不掐断球球正在播报的语音。
const BackchannelMaxDurationMS = 400

var backchannelLexicon = map[string]struct{}{
	"嗯": {}, "嗯嗯": {}, "嗯哼": {}, "哦": {}, "哦哦": {},
	"对": {}, "对对": {}, "对呀": {}, "对啊": {}, "是的": {}, "是啊": {},
	"哈哈": {}, "哈哈哈": {}, "确实": {}, "好": {}, "好的": {}, "行": {},
	"明白": {}, "了解": {}, "没毛病": {}, "没错": {}, "ok": {}, "yeah": {},
}

// BargeInVerdict 描述播报期检测到用户发声后的打断裁决。
type BargeInVerdict struct {
	ShouldInterrupt bool   `json:"shouldInterrupt"`
	Reason          string `json:"reason"` // "backchannel_filtered" | "real_speech" | "manual"
}

// EvaluateBargeIn 执行 Q19 自适应打断过滤：
//   - 手动点击打断按钮（manual=true）：始终立即打断；
//   - 语音时长 < 400ms 且转写完全落入附和词表：不打断，让球球把话说完；
//   - 其余真实插话：立即打断止损。
func EvaluateBargeIn(transcript string, durationMs int, manual bool) BargeInVerdict {
	if manual {
		return BargeInVerdict{ShouldInterrupt: true, Reason: "manual"}
	}
	norm := normalizeBackchannelText(transcript)
	if durationMs > 0 && durationMs < BackchannelMaxDurationMS && norm != "" {
		if _, ok := backchannelLexicon[norm]; ok {
			return BargeInVerdict{ShouldInterrupt: false, Reason: "backchannel_filtered"}
		}
	}
	return BargeInVerdict{ShouldInterrupt: true, Reason: "real_speech"}
}

func normalizeBackchannelText(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsPunct(r) || unicode.IsSpace(r) || unicode.IsSymbol(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
