package memoryindex

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"sort"
	"strings"
	"unicode"
)

// NormalizeText lowercases and trims searchable text so the derived index and
// query-side tokenization agree for the same input.
func NormalizeText(text string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(text))), " ")
}

// Tokenize produces deterministic search tokens: overlapping bigrams for CJK
// runs (single-character runs keep the character) and lowercased Latin/digit
// words of length >= 2. Output is sorted and unique.
func Tokenize(text string) []string {
	text = NormalizeText(text)
	if text == "" {
		return nil
	}
	seen := make(map[string]struct{})
	var cjk []rune
	var word []rune
	flushWord := func() {
		if len(word) >= 2 || (len(word) == 1 && unicode.IsDigit(word[0])) {
			seen[string(word)] = struct{}{}
		}
		word = word[:0]
	}
	flushCJK := func() {
		if len(cjk) == 0 {
			return
		}
		if len(cjk) == 1 {
			seen[string(cjk)] = struct{}{}
		} else {
			for index := 0; index+1 < len(cjk); index++ {
				seen[string(cjk[index:index+2])] = struct{}{}
			}
		}
		cjk = cjk[:0]
	}
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			flushWord()
			cjk = append(cjk, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			word = append(word, unicode.ToLower(r))
		default:
			flushCJK()
			flushWord()
		}
	}
	flushCJK()
	flushWord()
	if len(seen) == 0 {
		return nil
	}
	tokens := make([]string, 0, len(seen))
	for token := range seen {
		tokens = append(tokens, token)
	}
	sort.Strings(tokens)
	return tokens
}

// ContentHash hashes the normalized search text. It drives embedding cache
// reuse so unchanged memory content never triggers another provider call.
func ContentHash(searchText string) string {
	sum := sha256.Sum256([]byte(NormalizeText(searchText)))
	return hex.EncodeToString(sum[:])
}

// LexicalScore combines query token coverage and Jaccard overlap into 0..1.
func LexicalScore(queryTokens, documentTokens []string) float64 {
	if len(queryTokens) == 0 || len(documentTokens) == 0 {
		return 0
	}
	documentSet := make(map[string]struct{}, len(documentTokens))
	for _, token := range documentTokens {
		documentSet[token] = struct{}{}
	}
	overlap := 0
	for _, token := range queryTokens {
		if _, ok := documentSet[token]; ok {
			overlap++
		}
	}
	if overlap == 0 {
		return 0
	}
	union := len(queryTokens) + len(documentTokens) - overlap
	if union <= 0 {
		return 0
	}
	coverage := float64(overlap) / float64(len(queryTokens))
	jaccard := float64(overlap) / float64(union)
	return roundScore(0.6*coverage + 0.4*jaccard)
}

// Cosine returns the cosine similarity clamped to 0..1. Missing or mismatched
// vectors return ok=false so callers can mark the vector branch degraded.
func Cosine(left, right []float32) (float64, bool) {
	if len(left) == 0 || len(left) != len(right) {
		return 0, false
	}
	var dot, leftNorm, rightNorm float64
	for index := range left {
		l := float64(left[index])
		r := float64(right[index])
		dot += l * r
		leftNorm += l * l
		rightNorm += r * r
	}
	if leftNorm == 0 || rightNorm == 0 {
		return 0, false
	}
	similarity := dot / (math.Sqrt(leftNorm) * math.Sqrt(rightNorm))
	if similarity < 0 {
		return 0, true
	}
	if similarity > 1 {
		return 1, true
	}
	return roundScore(similarity), true
}

func roundScore(value float64) float64 {
	return math.Round(value*10000) / 10000
}
