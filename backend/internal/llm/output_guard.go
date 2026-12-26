package llm

import "strings"

const (
	toolCallOpenTag  = "<tool_call>"
	toolCallCloseTag = "</tool_call>"
)

// ToolCallTextFilter 流式过滤模型偶发泄漏的原生 <tool_call>...</tool_call> 语法，
// 跨分片截断安全，避免工具调用 XML 流入字幕与 TTS 语音合成。
type ToolCallTextFilter struct {
	buf string
}

func NewToolCallTextFilter() *ToolCallTextFilter {
	return &ToolCallTextFilter{}
}

func openPrefixTail(s string) int {
	maxLen := len(s)
	if len(toolCallOpenTag)-1 < maxLen {
		maxLen = len(toolCallOpenTag) - 1
	}
	for k := maxLen; k > 0; k-- {
		if strings.HasPrefix(toolCallOpenTag, s[len(s)-k:]) {
			return k
		}
	}
	return 0
}

// Feed 输入一段流式增量文本，返回可以安全下发给客户端/TTS 的干净文本。
func (f *ToolCallTextFilter) Feed(delta string) string {
	f.buf += delta
	var out strings.Builder
	for {
		start := strings.Index(f.buf, toolCallOpenTag)
		if start == -1 {
			keep := openPrefixTail(f.buf)
			out.WriteString(f.buf[:len(f.buf)-keep])
			f.buf = f.buf[len(f.buf)-keep:]
			return out.String()
		}
		out.WriteString(f.buf[:start])
		end := strings.Index(f.buf[start:], toolCallCloseTag)
		if end == -1 {
			f.buf = f.buf[start:]
			return out.String()
		}
		f.buf = f.buf[start+end+len(toolCallCloseTag):]
	}
}

// Flush 在回合结束时吐出安全尾部，未闭合的残留 <tool_call> 块直接丢弃。
func (f *ToolCallTextFilter) Flush() string {
	start := strings.Index(f.buf, toolCallOpenTag)
	var tail string
	if start == -1 {
		tail = f.buf
	} else {
		tail = f.buf[:start]
	}
	f.buf = ""
	return tail
}

// StripToolCallTags 对非流式完整文本执行一次性清理。
func StripToolCallTags(text string) string {
	f := NewToolCallTextFilter()
	return strings.TrimSpace(f.Feed(text) + f.Flush())
}
