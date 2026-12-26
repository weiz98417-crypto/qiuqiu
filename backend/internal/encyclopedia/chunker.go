package encyclopedia

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
)

const (
	defaultMaxChunkRunes = 450
	defaultOverlapRunes  = 60
)

type ParsedDoc struct {
	Slug        string
	Title       string
	Category    string
	DocType     string
	League      string
	Tags        []string
	Source      string
	Body        string
	ContentHash string
	Chunks      []Chunk
}

// ParseMarkdownDoc 解析带 YAML frontmatter 的足球百科 Markdown 文档并按 ## 标题切块，
// 保留 char_start / char_end 字符偏移以便引用回源。
func ParseMarkdownDoc(relPath, raw string) ParsedDoc {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	sum := sha256.Sum256([]byte(normalized))
	hash := hex.EncodeToString(sum[:])

	meta, body, bodyOffset := splitFrontmatter(normalized)
	slug := strings.TrimSuffix(filepath.ToSlash(relPath), ".md")
	category := ""
	if idx := strings.Index(slug, "/"); idx > 0 {
		category = slug[:idx]
	}

	title := meta["title"]
	if title == "" {
		base := filepath.Base(slug)
		title = strings.TrimSpace(base)
	}
	docType := meta["doc_type"]
	if docType == "" {
		docType = inferDocType(category)
	}
	league := meta["league"]
	source := meta["source"]
	tags := parseTags(meta["tags"])

	chunks := chunkMarkdown(slug, title, docType, league, tags, body, bodyOffset)
	return ParsedDoc{
		Slug:        slug,
		Title:       title,
		Category:    category,
		DocType:     docType,
		League:      league,
		Tags:        tags,
		Source:      source,
		Body:        normalized,
		ContentHash: hash,
		Chunks:      chunks,
	}
}

func splitFrontmatter(raw string) (map[string]string, string, int) {
	meta := map[string]string{}
	if !strings.HasPrefix(raw, "---\n") {
		return meta, raw, 0
	}
	rest := raw[4:]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		return meta, raw, 0
	}
	fm := rest[:end]
	bodyStart := 4 + end + 5
	for _, line := range strings.Split(fm, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:colon])
		v := strings.TrimSpace(line[colon+1:])
		v = strings.Trim(v, `"'`)
		meta[k] = v
	}
	return meta, raw[bodyStart:], bodyStart
}

func parseTags(raw string) []string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(strings.Trim(p, `"'`))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func inferDocType(category string) string {
	switch category {
	case "players", "legends", "coaches":
		return "bio"
	case "rules":
		return "rules"
	case "tactics":
		return "tactics"
	default:
		return "history"
	}
}

type sectionSlice struct {
	heading string
	text    string
	start   int
	end     int
}

func chunkMarkdown(slug, docTitle, docType, league string, tags []string, body string, bodyOffset int) []Chunk {
	sections := splitByHeadings(body, bodyOffset)
	var out []Chunk
	chunkNo := 0
	for secIdx, sec := range sections {
		trimmed := strings.TrimSpace(sec.text)
		if trimmed == "" {
			continue
		}
		titlePath := docTitle
		if sec.heading != "" {
			titlePath = docTitle + " > " + sec.heading
		}
		parts := splitLongSection(trimmed, defaultMaxChunkRunes, defaultOverlapRunes)
		for partIdx, part := range parts {
			pHash := sha256.Sum256([]byte(titlePath + "\n" + part))
			out = append(out, Chunk{
				Kind:         docType,
				SourcePath:   slug + ".md",
				DocTitle:     docTitle,
				SectionTitle: sec.heading,
				TitlePath:    titlePath,
				SectionNo:    secIdx,
				PartNo:       partIdx,
				ChunkNo:      chunkNo,
				CharStart:    sec.start,
				CharEnd:      sec.end,
				Body:         part,
				Grams:        ToGrams(titlePath + " " + part),
				League:       league,
				Tags:         tags,
				ContentHash:  hex.EncodeToString(pHash[:]),
			})
			chunkNo++
		}
	}
	return out
}

func splitByHeadings(body string, baseOffset int) []sectionSlice {
	lines := strings.Split(body, "\n")
	var sections []sectionSlice
	curHeading := ""
	var curLines []string
	curStart := baseOffset
	cursor := baseOffset

	flush := func(endPos int) {
		text := strings.Join(curLines, "\n")
		if strings.TrimSpace(text) != "" {
			sections = append(sections, sectionSlice{
				heading: curHeading,
				text:    text,
				start:   curStart,
				end:     endPos,
			})
		}
	}

	for _, line := range lines {
		lineLen := len(line) + 1
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "### ") {
			flush(cursor)
			curHeading = strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			curLines = nil
			curStart = cursor
		} else {
			curLines = append(curLines, line)
		}
		cursor += lineLen
	}
	flush(cursor)
	return sections
}

func splitLongSection(text string, maxRunes, overlap int) []string {
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return []string{text}
	}
	var parts []string
	start := 0
	for start < len(runes) {
		end := start + maxRunes
		if end >= len(runes) {
			parts = append(parts, strings.TrimSpace(string(runes[start:])))
			break
		}
		// 优先在句号/换行边界断开
		cut := end
		for k := end; k > start+maxRunes/2; k-- {
			r := runes[k-1]
			if r == '。' || r == '！' || r == '？' || r == '\n' {
				cut = k
				break
			}
		}
		parts = append(parts, strings.TrimSpace(string(runes[start:cut])))
		next := cut - overlap
		if next <= start {
			next = cut
		}
		start = next
	}
	return parts
}
