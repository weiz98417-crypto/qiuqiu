package encyclopedia

import (
	"strings"
	"unicode"
)

// ToGrams 把中英文混合文本切成适配 PostgreSQL simple FTS 的 2-gram 词串：
// 连续汉字做相邻 2-gram 滑窗（单字原样保留），拉丁字母与数字按整词小写保留。
// 这样在不依赖第三方中文分词扩展的情况下，即可在原生 pgvector/pg16 上稳定做中文召回。
func ToGrams(text string) string {
	var tokens []string
	runes := []rune(text)
	n := len(runes)
	for i := 0; i < n; {
		r := runes[i]
		if isCJK(r) {
			j := i
			for j < n && isCJK(runes[j]) {
				j++
			}
			seg := runes[i:j]
			if len(seg) == 1 {
				tokens = append(tokens, string(seg))
			} else {
				for k := 0; k+2 <= len(seg); k++ {
					tokens = append(tokens, string(seg[k:k+2]))
				}
			}
			i = j
			continue
		}
		if isASCIIWord(r) {
			j := i
			for j < n && isASCIIWord(runes[j]) {
				j++
			}
			tokens = append(tokens, strings.ToLower(string(runes[i:j])))
			i = j
			continue
		}
		i++
	}
	return strings.Join(tokens, " ")
}

var queryStopGrams = map[string]struct{}{
	"什么": {}, "怎么": {}, "怎样": {}, "哪个": {}, "哪位": {}, "哪支": {}, "哪家": {},
	"是谁": {}, "发生": {}, "哪些": {}, "为什": {}, "多少": {}, "如何": {}, "到底": {},
	"的是": {}, "是的": {}, "有的": {}, "是有": {}, "什么样": {}, "怎么算": {}, "怎么样": {},
	"吗": {}, "呢": {}, "啊": {}, "吧": {}, "的": {}, "了": {}, "是": {}, "在": {},
}

// BuildORQuery 将用户提问转成 PostgreSQL to_tsquery('simple', ...) 的宽松 OR 查询串，
// 过滤高频疑问虚词 2-gram，去重并限制上限。
func BuildORQuery(query string) string {
	raw := ToGrams(query)
	if raw == "" {
		return ""
	}
	parts := strings.Fields(raw)
	seen := make(map[string]struct{}, len(parts))
	unique := make([]string, 0, len(parts))
	for _, p := range parts {
		if _, stop := queryStopGrams[p]; stop {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		cleaned := sanitizeTSLexeme(p)
		if cleaned == "" {
			continue
		}
		unique = append(unique, cleaned)
		if len(unique) >= 48 {
			break
		}
	}
	// 若全部被停用词过滤，退回未过滤词串
	if len(unique) == 0 {
		for _, p := range parts {
			cleaned := sanitizeTSLexeme(p)
			if cleaned != "" {
				unique = append(unique, cleaned)
			}
		}
	}
	return strings.Join(unique, " | ")
}

func sanitizeTSLexeme(s string) string {
	var b strings.Builder
	for _, r := range s {
		if isCJK(r) || isASCIIWord(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isCJK(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF)
}

func isASCIIWord(r rune) bool {
	return unicode.IsDigit(r) || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}
