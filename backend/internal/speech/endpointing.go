package speech

import (
	"context"
	"strings"
	"time"
	"unicode"

	"qiuqiu/internal/llm"
)

// EndpointDecision 是语义判停结论（阶段 2，Q6 裁决）：
// 区分用户“换气停顿”与“真正说完”，降低看球聊天时的误抢话率。
type EndpointDecision struct {
	IsComplete  bool    `json:"isComplete"`
	Probability float64 `json:"probability"`
	Source      string  `json:"source"` // "rule" | "flash" | "fallback"
}

// 明确表示话未说完的尾部连接词 / 悬停短语
var incompleteSuffixes = []string{
	"但是", "不过", "可是", "因为", "所以", "而且", "并且", "然后", "接着",
	"如果", "虽然", "哪怕", "只要", "除非", "或者", "还是", "就是", "比如",
	"我觉得", "我认为", "我想问", "我记得", "那个", "这个", "呃", "嗯", "那",
	"就是说", "也就是说", "顺便", "另外", "还有", "除了", "关于", "对于",
}

// SemanticEndpointer 实现两段式语义判停：
//   1. 毫秒级规则快判（未完连词悬停 → incomplete；句末终结标点且非单字 → complete）；
//   2. 模糊短句交由 mimo-v2.6-flash 短超时（450ms）判停，超时/异常时保守判完成不卡死。
type SemanticEndpointer struct {
	flash *llm.Client
}

func NewSemanticEndpointer(flash *llm.Client) *SemanticEndpointer {
	return &SemanticEndpointer{flash: flash}
}

func (e *SemanticEndpointer) Predict(ctx context.Context, text string) EndpointDecision {
	cleaned := strings.TrimSpace(text)
	if cleaned == "" {
		return EndpointDecision{IsComplete: false, Probability: 0.1, Source: "rule"}
	}
	// 1. 规则快判
	if d, decided := rulePredictEndpoint(cleaned); decided {
		return d
	}
	// 2. 轻量模型初判（mimo-v2.6-flash，450ms 硬超时）
	if e != nil && e.flash != nil {
		fCtx, cancel := context.WithTimeout(ctx, 450*time.Millisecond)
		defer cancel()
		res, err := e.flash.GenerateWithMessagesLimit(fCtx, []llm.Message{
			{
				Role:    "system",
				Content: "判断用户的中文口语是否已经说完一个完整意思。只输出一个词：DONE（已说完）或 WAIT（明显没说完在停顿）。",
			},
			{
				Role:    "user",
				Content: cleaned,
			},
		}, 0.0, 8)
		if err == nil {
			ans := strings.ToUpper(strings.TrimSpace(res.Text))
			if strings.Contains(ans, "WAIT") {
				return EndpointDecision{IsComplete: false, Probability: 0.25, Source: "flash"}
			}
			if strings.Contains(ans, "DONE") {
				return EndpointDecision{IsComplete: true, Probability: 0.88, Source: "flash"}
			}
		}
	}
	return EndpointDecision{IsComplete: true, Probability: 0.72, Source: "fallback"}
}

func rulePredictEndpoint(text string) (EndpointDecision, bool) {
	// 去掉末尾逗号/省略号后再检查悬停词
	noTrailComma := strings.TrimRight(text, "，,、… ")
	if noTrailComma == "" {
		return EndpointDecision{IsComplete: false, Probability: 0.1, Source: "rule"}, true
	}
	for _, suf := range incompleteSuffixes {
		if strings.HasSuffix(noTrailComma, suf) {
			return EndpointDecision{IsComplete: false, Probability: 0.15, Source: "rule"}, true
		}
	}
	runes := []rune(text)
	last := runes[len(runes)-1]
	if last == '？' || last == '?' || last == '！' || last == '!' || last == '。' {
		if len(runes) >= 2 {
			return EndpointDecision{IsComplete: true, Probability: 0.95, Source: "rule"}, true
		}
	}
	// 单个汉字/极短音节且无终结标点：多半是起音或停顿
	if countNonSpaceRunes(runes) <= 1 {
		return EndpointDecision{IsComplete: false, Probability: 0.2, Source: "rule"}, true
	}
	return EndpointDecision{}, false
}

func countNonSpaceRunes(runes []rune) int {
	n := 0
	for _, r := range runes {
		if !unicode.IsSpace(r) {
			n++
		}
	}
	return n
}
