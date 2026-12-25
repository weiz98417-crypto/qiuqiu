package encyclopedia

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	rrfK               = 60.0
	candidatePoolSize  = 30
	rerankWindowSize   = 14
	maxPreRerankPerDoc = 2
)

type Store struct {
	pool            *pgxpool.Pool
	embedder        Embedder
	reranker        Reranker
	rerankThreshold float64
	embedModel      string

	entityMu       sync.RWMutex
	entityCache    []Entity
	entityLoadedAt time.Time
}

type StoreOptions struct {
	Embedder        Embedder
	Reranker        Reranker
	RerankThreshold float64
	EmbedModel      string
}

func OpenStore(ctx context.Context, databaseURL string, opts StoreOptions) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return NewStoreFromPool(pool, opts), nil
}

func NewStoreFromPool(pool *pgxpool.Pool, opts StoreOptions) *Store {
	th := opts.RerankThreshold
	if th <= 0 {
		th = DefaultRerankThreshold
	}
	em := opts.EmbedModel
	if em == "" {
		em = "Qwen/Qwen3-Embedding-0.6B"
	}
	return &Store{
		pool:            pool,
		embedder:        opts.Embedder,
		reranker:        opts.Reranker,
		rerankThreshold: th,
		embedModel:      em,
	}
}

func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

func formatVector(vec []float32) string {
	if len(vec) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(vec) * 10)
	b.WriteByte('[')
	for i, v := range vec {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(v), 'f', 6, 32))
	}
	b.WriteByte(']')
	return b.String()
}

// UpsertDocWithChunks 幂等入库一篇文档及其切块；若 content_hash 相同且已有切片则跳过重建。
func (s *Store) UpsertDocWithChunks(ctx context.Context, doc Doc, chunks []Chunk, force bool) (int64, bool, error) {
	tagsJSON, _ := json.Marshal(doc.Tags)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var existingID int64
	var existingHash string
	var existingStatus string
	err = tx.QueryRow(ctx, `SELECT id, content_hash, status FROM encyclopedia_docs WHERE slug = $1`, doc.Slug).
		Scan(&existingID, &existingHash, &existingStatus)
	if err == nil && !force && existingHash == doc.ContentHash && existingStatus == "active" {
		var cnt int
		_ = tx.QueryRow(ctx, `SELECT count(*) FROM encyclopedia_chunks WHERE doc_id = $1`, existingID).Scan(&cnt)
		if cnt == len(chunks) && cnt > 0 {
			return existingID, false, nil
		}
	}

	var docID int64
	err = tx.QueryRow(ctx, `
		INSERT INTO encyclopedia_docs (slug, title, category, doc_type, league, tags, source, body, content_hash, status, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9, 'active', now())
		ON CONFLICT (slug) DO UPDATE SET
			title = EXCLUDED.title,
			category = EXCLUDED.category,
			doc_type = EXCLUDED.doc_type,
			league = EXCLUDED.league,
			tags = EXCLUDED.tags,
			source = EXCLUDED.source,
			body = EXCLUDED.body,
			content_hash = EXCLUDED.content_hash,
			status = 'active',
			updated_at = now()
		RETURNING id
	`, doc.Slug, doc.Title, doc.Category, doc.DocType, doc.League, string(tagsJSON), doc.Source, doc.Body, doc.ContentHash).Scan(&docID)
	if err != nil {
		return 0, false, fmt.Errorf("upsert encyclopedia_docs: %w", err)
	}

	if _, err := tx.Exec(ctx, `DELETE FROM encyclopedia_chunks WHERE doc_id = $1`, docID); err != nil {
		return 0, false, fmt.Errorf("clear old chunks: %w", err)
	}

	for _, ch := range chunks {
		cTags, _ := json.Marshal(ch.Tags)
		var vecArg any
		if len(ch.Embedding) == EmbedDim {
			vecArg = formatVector(ch.Embedding)
		}
		grams := ch.Grams
		if grams == "" {
			grams = ToGrams(ch.TitlePath + " " + ch.ContextPrefix + " " + ch.Body)
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO encyclopedia_chunks (
				doc_id, kind, source_path, doc_title, section_title, title_path,
				section_no, part_no, chunk_no, char_start, char_end,
				context_prefix, body, grams, league, tags, entity_qid,
				content_hash, embedding, embedding_model, updated_at
			) VALUES (
				$1, $2, $3, $4, $5, $6,
				$7, $8, $9, $10, $11,
				$12, $13, $14, $15, $16::jsonb, $17,
				$18, $19::vector, $20, now()
			)
			ON CONFLICT (source_path, section_no, part_no) DO UPDATE SET
				doc_id = EXCLUDED.doc_id,
				kind = EXCLUDED.kind,
				doc_title = EXCLUDED.doc_title,
				section_title = EXCLUDED.section_title,
				title_path = EXCLUDED.title_path,
				chunk_no = EXCLUDED.chunk_no,
				char_start = EXCLUDED.char_start,
				char_end = EXCLUDED.char_end,
				context_prefix = EXCLUDED.context_prefix,
				body = EXCLUDED.body,
				grams = EXCLUDED.grams,
				league = EXCLUDED.league,
				tags = EXCLUDED.tags,
				entity_qid = EXCLUDED.entity_qid,
				content_hash = EXCLUDED.content_hash,
				embedding = EXCLUDED.embedding,
				embedding_model = EXCLUDED.embedding_model,
				updated_at = now()
		`, docID, ch.Kind, ch.SourcePath, ch.DocTitle, ch.SectionTitle, ch.TitlePath,
			ch.SectionNo, ch.PartNo, ch.ChunkNo, ch.CharStart, ch.CharEnd,
			ch.ContextPrefix, ch.Body, grams, ch.League, string(cTags), ch.EntityQID,
			ch.ContentHash, vecArg, ch.EmbeddingModel)
		if err != nil {
			return 0, false, fmt.Errorf("insert chunk %s#%d/%d: %w", ch.SourcePath, ch.SectionNo, ch.PartNo, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, false, err
	}
	return docID, true, nil
}

// UpsertEntity 幂等写入 Wikidata 足球实体与中英别名。
func (s *Store) UpsertEntity(ctx context.Context, e Entity) error {
	aliasesJSON, _ := json.Marshal(e.Aliases)
	propsJSON, _ := json.Marshal(e.Properties)
	_, err := s.pool.Exec(ctx, `
		INSERT INTO football_entities (qid, kind, canonical_name, aliases, league, fd_team_id, tsdb_team_id, properties, summary_card, updated_at)
		VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7, $8::jsonb, $9, now())
		ON CONFLICT (qid) DO UPDATE SET
			kind = EXCLUDED.kind,
			canonical_name = EXCLUDED.canonical_name,
			aliases = EXCLUDED.aliases,
			league = EXCLUDED.league,
			fd_team_id = CASE WHEN EXCLUDED.fd_team_id > 0 THEN EXCLUDED.fd_team_id ELSE football_entities.fd_team_id END,
			tsdb_team_id = CASE WHEN EXCLUDED.tsdb_team_id <> '' THEN EXCLUDED.tsdb_team_id ELSE football_entities.tsdb_team_id END,
			properties = EXCLUDED.properties,
			summary_card = CASE WHEN EXCLUDED.summary_card <> '' THEN EXCLUDED.summary_card ELSE football_entities.summary_card END,
			updated_at = now()
	`, e.QID, e.Kind, e.CanonicalName, string(aliasesJSON), e.League, e.FDTeamID, e.TSDBTeamID, string(propsJSON), e.SummaryCard)
	if err == nil {
		s.invalidateEntityCache()
	}
	return err
}

func (s *Store) invalidateEntityCache() {
	s.entityMu.Lock()
	s.entityLoadedAt = time.Time{}
	s.entityMu.Unlock()
}

func (s *Store) ListEntities(ctx context.Context) ([]Entity, error) {
	s.entityMu.RLock()
	if time.Since(s.entityLoadedAt) < 2*time.Minute && len(s.entityCache) > 0 {
		out := make([]Entity, len(s.entityCache))
		copy(out, s.entityCache)
		s.entityMu.RUnlock()
		return out, nil
	}
	s.entityMu.RUnlock()

	rows, err := s.pool.Query(ctx, `
		SELECT qid, kind, canonical_name, aliases, league, fd_team_id, tsdb_team_id, properties, summary_card, updated_at
		FROM football_entities ORDER BY kind, canonical_name
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Entity
	for rows.Next() {
		var e Entity
		var aliasesRaw, propsRaw []byte
		if err := rows.Scan(&e.QID, &e.Kind, &e.CanonicalName, &aliasesRaw, &e.League, &e.FDTeamID, &e.TSDBTeamID, &propsRaw, &e.SummaryCard, &e.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(aliasesRaw, &e.Aliases)
		_ = json.Unmarshal(propsRaw, &e.Properties)
		list = append(list, e)
	}
	s.entityMu.Lock()
	s.entityCache = list
	s.entityLoadedAt = time.Now()
	s.entityMu.Unlock()
	return list, nil
}

// ResolveEntity 从用户问题里按最长名称/别名匹配足球实体。
func (s *Store) ResolveEntity(ctx context.Context, text string) (*Entity, error) {
	entities, err := s.ListEntities(ctx)
	if err != nil {
		return nil, err
	}
	return MatchEntityInText(entities, text), nil
}

// MatchEntityInText 纯函数实现实体别名最长匹配，便于单元测试与离线复用。
func MatchEntityInText(entities []Entity, text string) *Entity {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return nil
	}
	var best *Entity
	bestLen := 0
	for i := range entities {
		e := &entities[i]
		candidates := make([]string, 0, len(e.Aliases)+1)
		candidates = append(candidates, e.CanonicalName)
		candidates = append(candidates, e.Aliases...)
		for _, alias := range candidates {
			a := strings.ToLower(strings.TrimSpace(alias))
			if len([]rune(a)) < 2 {
				continue
			}
			if strings.Contains(lower, a) && len([]rune(a)) > bestLen {
				bestLen = len([]rune(a))
				cp := *e
				best = &cp
			}
		}
	}
	return best
}

// HybridSearch 执行双路召回（2-gram FTS + pgvector 余弦）+ RRF 融合 + 新闻 72h 衰减 + Qwen3-Reranker 精排。
func (s *Store) HybridSearch(ctx context.Context, query string, topK int) (SearchResult, error) {
	if topK <= 0 {
		topK = DefaultTopK
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return SearchResult{NoMatch: true}, nil
	}

	var res SearchResult
	if ent, err := s.ResolveEntity(ctx, query); err == nil && ent != nil {
		res.ResolvedEntity = ent
	}

	// 1. 关键词路（2-gram FTS，保持原查询不强拼长标准名以免稀释稀缺词）
	kwHits, err := s.searchKeyword(ctx, query, candidatePoolSize)
	if err != nil {
		return res, fmt.Errorf("keyword search: %w", err)
	}

	// 2. 向量路（pgvector 余弦；embedder 缺席或失败时平滑降级到 keyword-only）
	var vecHits []SearchHit
	if s.embedder != nil {
		qVec, embErr := s.embedder.Embed(ctx, query)
		if embErr != nil || len(qVec) != EmbedDim {
			res.Degraded = true
			res.DegradeReason = "embedding_unavailable"
		} else {
			vecHits, err = s.searchVector(ctx, qVec, candidatePoolSize)
			if err != nil {
				res.Degraded = true
				res.DegradeReason = "vector_query_failed"
			}
		}
	} else {
		res.Degraded = true
		res.DegradeReason = "embedding_unconfigured"
	}

	// 3. RRF 融合 + 新闻 72 小时衰减
	fused := FuseRRF(kwHits, vecHits, time.Now().UTC())
	if len(fused) == 0 {
		res.NoMatch = true
		return res, nil
	}

	// 4. 按文档去重限流（每篇最多 2 块进精排窗，避免单篇长文垄断前 20 候选）
	window := make([]SearchHit, 0, rerankWindowSize)
	docCount := make(map[string]int, rerankWindowSize)
	for _, h := range fused {
		dk := h.SourcePath
		if docCount[dk] >= maxPreRerankPerDoc {
			continue
		}
		docCount[dk]++
		window = append(window, h)
		if len(window) >= rerankWindowSize {
			break
		}
	}
	selected := window
	if s.reranker != nil {
		docs := make([]string, len(window))
		for i, h := range window {
			var b strings.Builder
			if h.ContextPrefix != "" {
				b.WriteString(h.ContextPrefix)
				b.WriteString("\n")
			}
			b.WriteString(h.TitlePath)
			b.WriteString("\n")
			b.WriteString(h.Body)
			docs[i] = b.String()
		}
		// 请求比 topK 稍宽的精排列表，便于按 doc 去重后凑齐 topK 篇不同文档
		reqTopN := topK * 3
		if reqTopN > len(window) {
			reqTopN = len(window)
		}
		scores, rErr := s.reranker.Rerank(ctx, query, docs, reqTopN)
		if rErr != nil {
			res.Degraded = true
			if res.DegradeReason == "" {
				res.DegradeReason = "rerank_failed"
			}
		} else {
			res.RerankUsed = true
			var passed []SearchHit
			seenDoc := make(map[string]bool, topK)
			var overflow []SearchHit
			for _, sc := range scores {
				if sc.Index < 0 || sc.Index >= len(window) {
					continue
				}
				hit := window[sc.Index]
				hit.RerankScore = sc.Score
				hit.FinalScore = sc.Score
				if sc.Score >= s.rerankThreshold {
					if !seenDoc[hit.SourcePath] {
						seenDoc[hit.SourcePath] = true
						passed = append(passed, hit)
					} else {
						overflow = append(overflow, hit)
					}
				}
			}
			// 若不同文档不足 topK，再用同文档高分块补齐
			for _, h := range overflow {
				if len(passed) >= topK {
					break
				}
				passed = append(passed, h)
			}
			selected = passed
		}
	}
	if !res.RerankUsed {
		dedup := make([]SearchHit, 0, topK)
		seenDoc := make(map[string]bool, topK)
		for _, h := range selected {
			if seenDoc[h.SourcePath] {
				continue
			}
			seenDoc[h.SourcePath] = true
			h.FinalScore = h.RRFScore
			dedup = append(dedup, h)
			if len(dedup) >= topK {
				break
			}
		}
		selected = dedup
	} else if len(selected) > topK {
		selected = selected[:topK]
	}

	if len(selected) == 0 {
		res.NoMatch = true
		return res, nil
	}
	res.Hits = selected
	res.Citations = make([]CitationRef, 0, len(selected))
	for _, h := range selected {
		res.Citations = append(res.Citations, CitationRef{
			SourceKind: h.SourceKind,
			SourcePath: h.SourcePath,
			TitlePath:  h.TitlePath,
			CharStart:  h.CharStart,
			CharEnd:    h.CharEnd,
			Score:      h.FinalScore,
		})
	}
	return res, nil
}

func (s *Store) searchKeyword(ctx context.Context, query string, limit int) ([]SearchHit, error) {
	tsq := BuildORQuery(query)
	if tsq == "" {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.doc_id, c.kind, c.source_path, c.title_path, c.context_prefix, c.body,
		       c.char_start, c.char_end,
		       ts_rank(c.grams_tsv, to_tsquery('simple', $1), 1) AS rank
		FROM encyclopedia_chunks c
		JOIN encyclopedia_docs d ON d.id = c.doc_id
		WHERE d.status = 'active' AND c.grams_tsv @@ to_tsquery('simple', $1)
		ORDER BY rank DESC
		LIMIT $2
	`, tsq, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hits []SearchHit
	for rows.Next() {
		var h SearchHit
		var kind string
		var rank float64
		if err := rows.Scan(&h.ChunkID, &h.DocID, &kind, &h.SourcePath, &h.TitlePath, &h.ContextPrefix, &h.Body, &h.CharStart, &h.CharEnd, &rank); err != nil {
			return nil, err
		}
		if kind == "entity" {
			h.SourceKind = "entity"
		} else {
			h.SourceKind = "encyclopedia"
		}
		h.RRFScore = rank
		hits = append(hits, h)
	}

	// 同时检索 30 天内足球 RSS 新闻
	nRows, nErr := s.pool.Query(ctx, `
		SELECT id, source_feed, url, title, summary_zh, published_at,
		       ts_rank_cd(grams_tsv, to_tsquery('simple', $1)) AS rank
		FROM news_items
		WHERE grams_tsv @@ to_tsquery('simple', $1)
		  AND published_at >= now() - interval '30 days'
		ORDER BY rank DESC
		LIMIT 6
	`, tsq)
	if nErr == nil {
		defer nRows.Close()
		for nRows.Next() {
			var h SearchHit
			var feed string
			var rank float64
			if err := nRows.Scan(&h.ChunkID, &feed, &h.URL, &h.TitlePath, &h.Body, &h.PublishedAt, &rank); err == nil {
				h.SourceKind = "news"
				h.SourcePath = h.URL
				h.ContextPrefix = "新闻源：" + feed
				h.RRFScore = rank
				hits = append(hits, h)
			}
		}
	}
	return hits, nil
}

func (s *Store) searchVector(ctx context.Context, vec []float32, limit int) ([]SearchHit, error) {
	vecStr := formatVector(vec)
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.doc_id, c.kind, c.source_path, c.title_path, c.context_prefix, c.body,
		       c.char_start, c.char_end,
		       1 - (c.embedding <=> $1::vector) AS sim
		FROM encyclopedia_chunks c
		JOIN encyclopedia_docs d ON d.id = c.doc_id
		WHERE d.status = 'active' AND c.embedding IS NOT NULL
		ORDER BY c.embedding <=> $1::vector ASC
		LIMIT $2
	`, vecStr, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hits []SearchHit
	for rows.Next() {
		var h SearchHit
		var kind string
		var sim float64
		if err := rows.Scan(&h.ChunkID, &h.DocID, &kind, &h.SourcePath, &h.TitlePath, &h.ContextPrefix, &h.Body, &h.CharStart, &h.CharEnd, &sim); err != nil {
			return nil, err
		}
		if kind == "entity" {
			h.SourceKind = "entity"
		} else {
			h.SourceKind = "encyclopedia"
		}
		h.RRFScore = sim
		hits = append(hits, h)
	}

	nRows, nErr := s.pool.Query(ctx, `
		SELECT id, source_feed, url, title, summary_zh, published_at,
		       1 - (embedding <=> $1::vector) AS sim
		FROM news_items
		WHERE embedding IS NOT NULL
		  AND published_at >= now() - interval '30 days'
		ORDER BY embedding <=> $1::vector ASC
		LIMIT 6
	`, vecStr)
	if nErr == nil {
		defer nRows.Close()
		for nRows.Next() {
			var h SearchHit
			var feed string
			var sim float64
			if err := nRows.Scan(&h.ChunkID, &feed, &h.URL, &h.TitlePath, &h.Body, &h.PublishedAt, &sim); err == nil {
				h.SourceKind = "news"
				h.SourcePath = h.URL
				h.ContextPrefix = "新闻源：" + feed
				h.RRFScore = sim
				hits = append(hits, h)
			}
		}
	}
	return hits, nil
}

// FuseRRF 执行双路 Reciprocal Rank Fusion，并对超过 72 小时的 RSS 新闻按半衰期降权。
func FuseRRF(kwHits, vecHits []SearchHit, now time.Time) []SearchHit {
	type entry struct {
		hit   SearchHit
		score float64
	}
	byKey := make(map[string]*entry, len(kwHits)+len(vecHits))
	hitKey := func(h SearchHit) string {
		return fmt.Sprintf("%s:%d:%s", h.SourceKind, h.ChunkID, h.SourcePath)
	}
	add := func(list []SearchHit, weight float64) {
		for rank, h := range list {
			k := hitKey(h)
			inc := weight / (rrfK + float64(rank+1))
			if cur, ok := byKey[k]; ok {
				cur.score += inc
			} else {
				cp := h
				byKey[k] = &entry{hit: cp, score: inc}
			}
		}
	}
	add(kwHits, 1.0)
	add(vecHits, 1.0)

	out := make([]SearchHit, 0, len(byKey))
	for _, e := range byKey {
		sc := e.score
		if e.hit.SourceKind == "news" && !e.hit.PublishedAt.IsZero() {
			age := now.Sub(e.hit.PublishedAt)
			if age > NewsFreshWindow {
				extraDays := age.Hours()/24.0 - 3.0
				sc *= math.Pow(0.5, extraDays/7.0)
			}
		}
		e.hit.RRFScore = sc
		out = append(out, e.hit)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].RRFScore > out[j].RRFScore
	})
	return out
}

func boostEntityHits(hits []SearchHit, ent *Entity) {
	if ent == nil || len(hits) == 0 {
		return
	}
	names := make([]string, 0, len(ent.Aliases)+1)
	if ent.CanonicalName != "" {
		names = append(names, strings.ToLower(ent.CanonicalName))
	}
	for _, a := range ent.Aliases {
		a = strings.ToLower(strings.TrimSpace(a))
		if len([]rune(a)) >= 2 {
			names = append(names, a)
		}
	}
	for i := range hits {
		tp := strings.ToLower(hits[i].TitlePath + " " + hits[i].SourcePath)
		for _, n := range names {
			if strings.Contains(tp, n) {
				hits[i].RRFScore += 0.012
				break
			}
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		return hits[i].RRFScore > hits[j].RRFScore
	})
}

// --- 管理与运营台 CRUD 方法 ---

func (s *Store) ListDocs(ctx context.Context, query, category string, limit, offset int) ([]Doc, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where := []string{"d.status = 'active'"}
	args := []any{}
	idx := 1
	if strings.TrimSpace(category) != "" {
		where = append(where, fmt.Sprintf("d.category = $%d", idx))
		args = append(args, strings.TrimSpace(category))
		idx++
	}
	if strings.TrimSpace(query) != "" {
		where = append(where, fmt.Sprintf("(d.title ILIKE $%d OR d.slug ILIKE $%d)", idx, idx))
		args = append(args, "%"+strings.TrimSpace(query)+"%")
		idx++
	}
	cond := strings.Join(where, " AND ")

	var total int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM encyclopedia_docs d WHERE "+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, offset)
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT d.id, d.slug, d.title, d.category, d.doc_type, d.league, d.tags, d.source, d.content_hash, d.status,
		       d.created_at, d.updated_at,
		       (SELECT count(*) FROM encyclopedia_chunks c WHERE c.doc_id = d.id) AS chunk_count
		FROM encyclopedia_docs d
		WHERE %s
		ORDER BY d.updated_at DESC, d.id DESC
		LIMIT $%d OFFSET $%d
	`, cond, idx, idx+1), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var docs []Doc
	for rows.Next() {
		var d Doc
		var tagsRaw []byte
		if err := rows.Scan(&d.ID, &d.Slug, &d.Title, &d.Category, &d.DocType, &d.League, &tagsRaw, &d.Source, &d.ContentHash, &d.Status, &d.CreatedAt, &d.UpdatedAt, &d.ChunkCount); err != nil {
			return nil, 0, err
		}
		_ = json.Unmarshal(tagsRaw, &d.Tags)
		docs = append(docs, d)
	}
	return docs, total, nil
}

func (s *Store) GetDoc(ctx context.Context, id int64) (Doc, error) {
	var d Doc
	var tagsRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT d.id, d.slug, d.title, d.category, d.doc_type, d.league, d.tags, d.source, d.body, d.content_hash, d.status,
		       d.created_at, d.updated_at,
		       (SELECT count(*) FROM encyclopedia_chunks c WHERE c.doc_id = d.id) AS chunk_count
		FROM encyclopedia_docs d WHERE d.id = $1
	`, id).Scan(&d.ID, &d.Slug, &d.Title, &d.Category, &d.DocType, &d.League, &tagsRaw, &d.Source, &d.Body, &d.ContentHash, &d.Status, &d.CreatedAt, &d.UpdatedAt, &d.ChunkCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return Doc{}, pgx.ErrNoRows
	}
	if err != nil {
		return Doc{}, err
	}
	_ = json.Unmarshal(tagsRaw, &d.Tags)
	return d, nil
}

func (s *Store) SoftDeleteDoc(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `UPDATE encyclopedia_docs SET status = 'deleted', updated_at = now() WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (s *Store) ListRSSFeeds(ctx context.Context) ([]RSSFeed, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, url, enabled, last_fetched_at, last_status, last_error
		FROM encyclopedia_rss_feeds ORDER BY id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []RSSFeed
	for rows.Next() {
		var f RSSFeed
		if err := rows.Scan(&f.ID, &f.Name, &f.URL, &f.Enabled, &f.LastFetchedAt, &f.LastStatus, &f.LastError); err != nil {
			return nil, err
		}
		list = append(list, f)
	}
	return list, nil
}

func (s *Store) SetRSSFeedEnabled(ctx context.Context, id string, enabled bool) error {
	tag, err := s.pool.Exec(ctx, `UPDATE encyclopedia_rss_feeds SET enabled = $2, updated_at = now() WHERE id = $1`, id, enabled)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (s *Store) UpdateRSSFeedStatus(ctx context.Context, id, status, lastErr string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE encyclopedia_rss_feeds
		SET last_fetched_at = now(), last_status = $2, last_error = $3, updated_at = now()
		WHERE id = $1
	`, id, status, lastErr)
	return err
}

func (s *Store) InsertNewsItem(ctx context.Context, item NewsItem) (bool, error) {
	tagsJSON, _ := json.Marshal(item.LeagueTags)
	var vecArg any
	if len(item.Embedding) == EmbedDim {
		vecArg = formatVector(item.Embedding)
	}
	grams := item.Grams
	if grams == "" {
		grams = ToGrams(item.Title + " " + item.SummaryZH)
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO news_items (source_feed, url, url_hash, title, title_hash, summary_zh, grams, league_tags, published_at, embedding, embedding_model)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9, $10::vector, $11)
		ON CONFLICT DO NOTHING
	`, item.SourceFeed, item.URL, item.URLHash, item.Title, item.TitleHash, item.SummaryZH, grams, string(tagsJSON), item.PublishedAt, vecArg, item.EmbeddingModel)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (s *Store) ListRecentNews(ctx context.Context, limit int) ([]NewsItem, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, source_feed, url, url_hash, title, title_hash, summary_zh, league_tags, published_at
		FROM news_items ORDER BY published_at DESC LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []NewsItem
	for rows.Next() {
		var n NewsItem
		var tagsRaw []byte
		if err := rows.Scan(&n.ID, &n.SourceFeed, &n.URL, &n.URLHash, &n.Title, &n.TitleHash, &n.SummaryZH, &tagsRaw, &n.PublishedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(tagsRaw, &n.LeagueTags)
		list = append(list, n)
	}
	return list, nil
}

func (s *Store) PruneOldNews(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM news_items WHERE published_at < now() - interval '30 days'`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (s *Store) SaveEvalRun(ctx context.Context, run EvalRun) error {
	detailsJSON, _ := json.Marshal(run.Details)
	_, err := s.pool.Exec(ctx, `
		INSERT INTO encyclopedia_eval_runs (id, suite, status, total, passed, hit_at_4, mrr, details, triggered_by, created_at, finished_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9, COALESCE($10, now()), $11)
		ON CONFLICT (id) DO UPDATE SET
			status = EXCLUDED.status,
			total = EXCLUDED.total,
			passed = EXCLUDED.passed,
			hit_at_4 = EXCLUDED.hit_at_4,
			mrr = EXCLUDED.mrr,
			details = EXCLUDED.details,
			finished_at = EXCLUDED.finished_at
	`, run.ID, run.Suite, run.Status, run.Total, run.Passed, run.HitAt4, run.MRR, string(detailsJSON), run.TriggeredBy, nullTime(run.CreatedAt), run.FinishedAt)
	return err
}

func (s *Store) ListEvalRuns(ctx context.Context, limit int) ([]EvalRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, suite, status, total, passed, hit_at_4, mrr, details, triggered_by, created_at, finished_at
		FROM encyclopedia_eval_runs ORDER BY created_at DESC LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []EvalRun
	for rows.Next() {
		var r EvalRun
		var raw []byte
		if err := rows.Scan(&r.ID, &r.Suite, &r.Status, &r.Total, &r.Passed, &r.HitAt4, &r.MRR, &raw, &r.TriggeredBy, &r.CreatedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &r.Details)
		list = append(list, r)
	}
	return list, nil
}

func (s *Store) Stats(ctx context.Context) (docsCount, chunksCount, embeddedCount, entitiesCount, newsCount int, err error) {
	err = s.pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM encyclopedia_docs WHERE status = 'active'),
			(SELECT count(*) FROM encyclopedia_chunks c JOIN encyclopedia_docs d ON d.id = c.doc_id WHERE d.status = 'active'),
			(SELECT count(*) FROM encyclopedia_chunks c JOIN encyclopedia_docs d ON d.id = c.doc_id WHERE d.status = 'active' AND c.embedding IS NOT NULL),
			(SELECT count(*) FROM football_entities),
			(SELECT count(*) FROM news_items)
	`).Scan(&docsCount, &chunksCount, &embeddedCount, &entitiesCount, &newsCount)
	return
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
