// Command ingest-encyclopedia 负责把 676 篇足球百科 Markdown、离线块级上下文快照与
// 229 条 Wikidata 实体别名库幂等入库到 PostgreSQL pgvector（默认 Qwen/Qwen3-Embedding-0.6B）。
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"qiuqiu/internal/encyclopedia"
	"qiuqiu/internal/llm"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
)

type contextSnapshotRow struct {
	SourcePath    string `json:"sourcePath"`
	SectionNo     int    `json:"sectionNo"`
	PartNo        int    `json:"partNo"`
	TitlePath     string `json:"titlePath"`
	ContextPrefix string `json:"contextPrefix"`
}

type entitySnapshotRow struct {
	QID           string         `json:"qid"`
	Kind          string         `json:"kind"`
	CanonicalName string         `json:"canonicalName"`
	Aliases       []string       `json:"aliases"`
	League        string         `json:"league"`
	FDTeamID      int            `json:"fdTeamId"`
	TSDBTeamID    string         `json:"tsdbTeamId"`
	Properties    map[string]any `json:"properties"`
	SummaryCard   string         `json:"summaryCard"`
}

type batchEmbedder struct {
	baseURL    string
	model      string
	apiKey     string
	httpClient *http.Client
}

func (b *batchEmbedder) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	payload := map[string]any{
		"model": b.model,
		"input": texts,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt*2) * time.Second)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(b.baseURL, "/")+"/embeddings", bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+b.apiKey)
		resp, err := b.httpClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("embed http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
			continue
		}
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("embed http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		var parsed struct {
			Data []struct {
				Index     int       `json:"index"`
				Embedding []float32 `json:"embedding"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		out := make([][]float32, len(texts))
		for _, item := range parsed.Data {
			if item.Index >= 0 && item.Index < len(out) {
				out[item.Index] = item.Embedding
			}
		}
		return out, nil
	}
	return nil, lastErr
}

func loadContextSnapshot(path string) map[string]string {
	m := map[string]string{}
	if path == "" {
		return m
	}
	f, err := os.Open(path)
	if err != nil {
		return m
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var row contextSnapshotRow
		if json.Unmarshal(sc.Bytes(), &row) == nil && row.ContextPrefix != "" {
			key1 := fmt.Sprintf("%s#%d#%d", filepath.ToSlash(row.SourcePath), row.SectionNo, row.PartNo)
			m[key1] = row.ContextPrefix
			if row.TitlePath != "" {
				m["tp:"+row.TitlePath] = row.ContextPrefix
			}
		}
	}
	return m
}

func main() {
	_ = godotenv.Load("../.env", ".env")
	contentDir := flag.String("content-dir", `D:\projects\qiuqiu\content`, "football markdown corpus directory")
	contextSnap := flag.String("context-snapshot", "../evals/snapshots/encyclopedia-context.jsonl", "deterministic context prefix snapshot JSONL")
	entitiesSnap := flag.String("entities-snapshot", "../evals/snapshots/football-entities.json", "Wikidata entities JSON snapshot")
	migrationsFile := flag.String("migration", "migrations/067_football_encyclopedia.sql", "migration SQL to ensure applied")
	batchSize := flag.Int("batch", 16, "embedding batch size")
	force := flag.Bool("force", false, "force re-ingest even if hash unchanged")
	genMissingCtx := flag.Bool("gen-context", false, "generate missing chunk contexts with mimo-v2.6-flash")
	flag.Parse()

	dbURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dbURL == "" {
		log.Fatal("DATABASE_URL is required")
	}
	embedURL := strings.TrimSpace(os.Getenv("EMBEDDING_BASE_URL"))
	if embedURL == "" {
		embedURL = "https://api.siliconflow.cn/v1"
	}
	embedModel := strings.TrimSpace(os.Getenv("EMBEDDING_MODEL"))
	if embedModel == "" {
		embedModel = "Qwen/Qwen3-Embedding-0.6B"
	}
	embedKey := strings.TrimSpace(os.Getenv("EMBEDDING_API_KEY"))
	if embedKey == "" {
		embedKey = strings.TrimSpace(os.Getenv("SILICONFLOW_API_KEY"))
	}
	if embedKey == "" {
		log.Fatal("SILICONFLOW_API_KEY or EMBEDDING_API_KEY is required")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		log.Fatalf("pgxpool: %v", err)
	}
	defer pool.Close()

	// Ensure 067 migration applied cleanly (idempotent)
	if *migrationsFile != "" {
		if sqlBytes, err := os.ReadFile(*migrationsFile); err == nil {
			if _, err := pool.Exec(ctx, string(sqlBytes)); err != nil {
				log.Fatalf("apply migration %s: %v", *migrationsFile, err)
			}
			log.Printf("Migration ensured: %s", *migrationsFile)
		}
	}

	store := encyclopedia.NewStoreFromPool(pool, encyclopedia.StoreOptions{EmbedModel: embedModel})
	embedder := &batchEmbedder{
		baseURL:    embedURL,
		model:      embedModel,
		apiKey:     embedKey,
		httpClient: &http.Client{Timeout: 45 * time.Second},
	}

	var flashClient *llm.Client
	if *genMissingCtx && strings.TrimSpace(os.Getenv("MIMO_API_KEY")) != "" {
		fastModel := strings.TrimSpace(os.Getenv("MIMO_FAST_MODEL"))
		if fastModel == "" {
			fastModel = "mimo-v2.6-flash"
		}
		flashClient = llm.NewClient(os.Getenv("MIMO_BASE_URL"), os.Getenv("MIMO_API_KEY"), fastModel)
	}

	// 1. Import Wikidata entities + summary cards
	if *entitiesSnap != "" {
		if raw, err := os.ReadFile(*entitiesSnap); err == nil {
			var entities []entitySnapshotRow
			if err := json.Unmarshal(raw, &entities); err != nil {
				log.Fatalf("parse entities snapshot: %v", err)
			}
			for _, e := range entities {
				if err := store.UpsertEntity(ctx, encyclopedia.Entity{
					QID:           e.QID,
					Kind:          e.Kind,
					CanonicalName: e.CanonicalName,
					Aliases:       e.Aliases,
					League:        e.League,
					FDTeamID:      e.FDTeamID,
					TSDBTeamID:    e.TSDBTeamID,
					Properties:    e.Properties,
					SummaryCard:   e.SummaryCard,
				}); err != nil {
					log.Printf("warn upsert entity %s: %v", e.QID, err)
				}
			}
			log.Printf("Upserted %d Wikidata football entities", len(entities))
		}
	}

	// 2. Scan and parse all Markdown docs
	ctxMap := loadContextSnapshot(*contextSnap)
	log.Printf("Loaded %d cached context prefixes from %s", len(ctxMap), *contextSnap)

	var mdFiles []string
	err = filepath.WalkDir(*contentDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			mdFiles = append(mdFiles, path)
		}
		return nil
	})
	if err != nil {
		log.Fatalf("walk content dir: %v", err)
	}
	log.Printf("Discovered %d markdown files in %s", len(mdFiles), *contentDir)

	// Check existing hashes so incremental reruns skip unchanged docs
	existingHashes := map[string]string{}
	if !*force {
		rows, err := pool.Query(ctx, `SELECT slug, content_hash FROM encyclopedia_docs WHERE status = 'active'`)
		if err == nil {
			for rows.Next() {
				var slug, h string
				if rows.Scan(&slug, &h) == nil {
					existingHashes[slug] = h
				}
			}
			rows.Close()
		}
	}

	ingestedDocs := 0
	skippedDocs := 0
	totalChunks := 0

	for idx, fp := range mdFiles {
		rel, _ := filepath.Rel(*contentDir, fp)
		rel = filepath.ToSlash(rel)
		rawBytes, err := os.ReadFile(fp)
		if err != nil {
			log.Printf("read %s: %v", rel, err)
			continue
		}
		parsed := encyclopedia.ParseMarkdownDoc(rel, string(rawBytes))
		if !*force && existingHashes[parsed.Slug] == parsed.ContentHash {
			skippedDocs++
			continue
		}

		// Attach cached or generated context prefixes
		for i := range parsed.Chunks {
			ch := &parsed.Chunks[i]
			k1 := fmt.Sprintf("%s#%d#%d", ch.SourcePath, ch.SectionNo, ch.PartNo)
			if c, ok := ctxMap[k1]; ok {
				ch.ContextPrefix = c
			} else if c, ok := ctxMap["tp:"+ch.TitlePath]; ok {
				ch.ContextPrefix = c
			} else if flashClient != nil {
				res, gErr := flashClient.GenerateWithMessagesLimit(ctx, []llm.Message{
					{Role: "system", Content: "用 1 句简体中文（不超过 45 字）概括以下足球百科片段在全文中的定位背景，便于检索匹配。"},
					{Role: "user", Content: fmt.Sprintf("文档：%s\n片段：%s", ch.TitlePath, ch.Body)},
				}, 0.1, 80)
				if gErr == nil {
					ch.ContextPrefix = llm.StripToolCallTags(res.Text)
				}
			}
			ch.Grams = encyclopedia.ToGrams(ch.TitlePath + " " + ch.ContextPrefix + " " + ch.Body)
			ch.EmbeddingModel = embedModel
		}

		// Batch embed chunks with Qwen3-Embedding-0.6B
		for start := 0; start < len(parsed.Chunks); start += *batchSize {
			end := start + *batchSize
			if end > len(parsed.Chunks) {
				end = len(parsed.Chunks)
			}
			inputs := make([]string, end-start)
			for i := start; i < end; i++ {
				ch := parsed.Chunks[i]
				var sb strings.Builder
				sb.WriteString(ch.TitlePath)
				if ch.ContextPrefix != "" {
					sb.WriteString("\n")
					sb.WriteString(ch.ContextPrefix)
				}
				sb.WriteString("\n")
				sb.WriteString(ch.Body)
				inputs[i-start] = sb.String()
			}
			vecs, eErr := embedder.EmbedBatch(ctx, inputs)
			if eErr != nil {
				log.Fatalf("embed batch failed at doc %s: %v", rel, eErr)
			}
			for i := start; i < end; i++ {
				parsed.Chunks[i].Embedding = vecs[i-start]
			}
		}

		_, updated, err := store.UpsertDocWithChunks(ctx, encyclopedia.Doc{
			Slug:        parsed.Slug,
			Title:       parsed.Title,
			Category:    parsed.Category,
			DocType:     parsed.DocType,
			League:      parsed.League,
			Tags:        parsed.Tags,
			Source:      parsed.Source,
			Body:        parsed.Body,
			ContentHash: parsed.ContentHash,
		}, parsed.Chunks, *force)
		if err != nil {
			log.Fatalf("upsert doc %s: %v", rel, err)
		}
		if updated {
			ingestedDocs++
			totalChunks += len(parsed.Chunks)
		} else {
			skippedDocs++
		}
		if (idx+1)%50 == 0 || idx+1 == len(mdFiles) {
			log.Printf("Progress: %d/%d files (ingested=%d, skipped=%d, chunks=%d)", idx+1, len(mdFiles), ingestedDocs, skippedDocs, totalChunks)
		}
	}

	docsCnt, chunksCnt, embCnt, entCnt, newsCnt, _ := store.Stats(ctx)
	log.Printf("DONE! DB stats: docs=%d chunks=%d embedded=%d entities=%d news=%d", docsCnt, chunksCnt, embCnt, entCnt, newsCnt)
}
