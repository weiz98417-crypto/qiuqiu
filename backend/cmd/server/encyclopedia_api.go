package main

// 足球百科 RAG、RSS 新闻、联网热开关、百科引用投影与评测看板运营 API（阶段 1）：
// 复用 mountRoutes、operatorClaims、executeOperatorWrite 与 operator_audit：
//   - traceReadScope（director + auditor）：只读查询统计、文档、新闻、RSS 源、百科引用、评测历史；
//   - matchWriteScope（仅 director）：编辑/新增/软删百科文档、启停/手动抓取 RSS、切换 web_search、触发评测。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/config"
	"qiuqiu/internal/encyclopedia"
	"qiuqiu/internal/interaction"
	"qiuqiu/internal/llm"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/operatorauth"
	"qiuqiu/internal/operatorwrite"

	"github.com/jackc/pgx/v5"
)

type encyclopediaAPI struct {
	cfg        *config.Config
	authz      operatorAuthz
	store      *encyclopedia.Store
	embedder   encyclopedia.Embedder
	rssFetcher *encyclopedia.RSSFetcher
	webSearch  *llm.WebSearchClient
	writes     *operatorwrite.Service
	operators  operatorauth.Directory
	matches    matchstate.Repository
	traces     companion.TraceReader
	ledger     interaction.Ledger
}

type newsFlashSummarizer struct {
	client *llm.Client
}

func (s newsFlashSummarizer) SummarizeNewsZH(ctx context.Context, title, desc string) (string, error) {
	if s.client == nil {
		return "", fmt.Errorf("llm client unavailable")
	}
	res, err := s.client.GenerateWithMessagesLimit(ctx, []llm.Message{
		{Role: "system", Content: "把下面的英文足球新闻客观摘要为 2 到 3 句简体中文，保留球队名、球员名、比分与关键时间，不编造。"},
		{Role: "user", Content: fmt.Sprintf("标题：%s\n内容：%s", title, desc)},
	}, 0.2, 180)
	if err != nil {
		return "", err
	}
	return llm.StripToolCallTags(res.Text), nil
}

func handleEncyclopediaAPI(deps encyclopediaAPI) http.HandlerFunc {
	return mountRoutes(deps.cfg, deps.authz, []route{
		{method: http.MethodGet, pattern: "/api/console/encyclopedia/stats", scope: traceReadScope, handler: deps.handleStats},
		{method: http.MethodGet, pattern: "/api/console/encyclopedia/docs", scope: traceReadScope, handler: deps.handleListDocs},
		{method: http.MethodPost, pattern: "/api/console/encyclopedia/docs", scope: matchWriteScope, handler: deps.handleUpsertDoc},
		{method: http.MethodGet, pattern: "/api/console/encyclopedia/docs/{docId}", scope: traceReadScope, handler: deps.handleGetDoc},
		{method: http.MethodPut, pattern: "/api/console/encyclopedia/docs/{docId}", scope: matchWriteScope, handler: deps.handleUpdateDoc},
		{method: http.MethodDelete, pattern: "/api/console/encyclopedia/docs/{docId}", scope: matchWriteScope, handler: deps.handleDeleteDoc},
		{method: http.MethodGet, pattern: "/api/console/encyclopedia/search", scope: traceReadScope, handler: deps.handleSearch},
		{method: http.MethodGet, pattern: "/api/console/encyclopedia/citations", scope: traceReadScope, handler: deps.handleListCitations},
		{method: http.MethodGet, pattern: "/api/console/encyclopedia/feeds", scope: traceReadScope, handler: deps.handleListFeeds},
		{method: http.MethodPut, pattern: "/api/console/encyclopedia/feeds/{feedId}", scope: matchWriteScope, handler: deps.handleToggleFeed},
		{method: http.MethodPost, pattern: "/api/console/encyclopedia/feeds/fetch", scope: matchWriteScope, handler: deps.handleFetchFeeds},
		{method: http.MethodGet, pattern: "/api/console/encyclopedia/news", scope: traceReadScope, handler: deps.handleListNews},
		{method: http.MethodGet, pattern: "/api/console/encyclopedia/settings", scope: traceReadScope, handler: deps.handleGetSettings},
		{method: http.MethodPut, pattern: "/api/console/encyclopedia/settings", scope: matchWriteScope, handler: deps.handlePutSettings},
		{method: http.MethodGet, pattern: "/api/console/evals/runs", scope: traceReadScope, handler: deps.handleListEvals},
		{method: http.MethodPost, pattern: "/api/console/evals/runs", scope: matchWriteScope, handler: deps.handleTriggerEval},
	})
}

func encyclopediaUnavailable(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "足球百科服务需要持久化数据库连接（DATABASE_URL）"})
}

func (a encyclopediaAPI) handleStats(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		encyclopediaUnavailable(w)
		return
	}
	docs, chunks, embedded, entities, news, err := a.store.Stats(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"docs":             docs,
		"chunks":           chunks,
		"embeddedChunks":   embedded,
		"entities":         entities,
		"news":             news,
		"embedModel":       a.cfg.EmbeddingModel,
		"rerankModel":      a.cfg.RerankerModel,
		"webSearchEnabled": a.webSearch != nil && a.webSearch.Enabled(),
	})
}

func (a encyclopediaAPI) handleListDocs(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		encyclopediaUnavailable(w)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	cat := strings.TrimSpace(r.URL.Query().Get("category"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	docs, total, err := a.store.ListDocs(r.Context(), q, cat, limit, offset)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": docs, "total": total})
}

func (a encyclopediaAPI) handleGetDoc(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		encyclopediaUnavailable(w)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("docId"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的 docId"})
		return
	}
	doc, err := a.store.GetDoc(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "文档不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (a encyclopediaAPI) handleUpsertDoc(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		encyclopediaUnavailable(w)
		return
	}
	claims, ok := operatorClaims(a.authz, w, r)
	if !ok {
		return
	}
	var payload struct {
		Slug string `json:"slug"`
		Body string `json:"body"`
	}
	body, err := decodeOperatorJSON(w, r, &payload)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON 解析失败"})
		return
	}
	slug := strings.TrimSpace(payload.Slug)
	if slug == "" || strings.TrimSpace(payload.Body) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "slug 与 body 均不能为空"})
		return
	}
	executeOperatorWrite(w, r, a.writes, "encyclopedia", "encyclopedia.doc.upsert", body, func(ctx context.Context) (operatorwrite.Response, error) {
		docID, err := a.saveAndEmbedDoc(ctx, slug, payload.Body)
		if err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
		}
		doc, _ := a.store.GetDoc(ctx, docID)
		appendOperatorAudit(a.operators, claims, "encyclopedia.doc.upsert", slug)
		return operatorwrite.JSONResponse(http.StatusOK, doc)
	})
}

func (a encyclopediaAPI) handleUpdateDoc(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		encyclopediaUnavailable(w)
		return
	}
	claims, ok := operatorClaims(a.authz, w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("docId"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的 docId"})
		return
	}
	existing, err := a.store.GetDoc(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "文档不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	var payload struct {
		Body string `json:"body"`
	}
	body, err := decodeOperatorJSON(w, r, &payload)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON 解析失败"})
		return
	}
	if strings.TrimSpace(payload.Body) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body 不能为空"})
		return
	}
	executeOperatorWrite(w, r, a.writes, "encyclopedia", "encyclopedia.doc.update", body, func(ctx context.Context) (operatorwrite.Response, error) {
		docID, err := a.saveAndEmbedDoc(ctx, existing.Slug, payload.Body)
		if err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
		}
		doc, _ := a.store.GetDoc(ctx, docID)
		appendOperatorAudit(a.operators, claims, "encyclopedia.doc.update", existing.Slug)
		return operatorwrite.JSONResponse(http.StatusOK, doc)
	})
}

func (a encyclopediaAPI) saveAndEmbedDoc(ctx context.Context, slug, rawBody string) (int64, error) {
	parsed := encyclopedia.ParseMarkdownDoc(slug+".md", rawBody)
	for i := range parsed.Chunks {
		if a.embedder != nil {
			text := parsed.Chunks[i].TitlePath + "\n" + parsed.Chunks[i].Body
			if vec, err := a.embedder.Embed(ctx, text); err == nil && len(vec) == encyclopedia.EmbedDim {
				parsed.Chunks[i].Embedding = vec
				parsed.Chunks[i].EmbeddingModel = a.cfg.EmbeddingModel
			}
		}
	}
	docID, _, err := a.store.UpsertDocWithChunks(ctx, encyclopedia.Doc{
		Slug:        parsed.Slug,
		Title:       parsed.Title,
		Category:    parsed.Category,
		DocType:     parsed.DocType,
		League:      parsed.League,
		Tags:        parsed.Tags,
		Source:      parsed.Source,
		Body:        parsed.Body,
		ContentHash: parsed.ContentHash,
	}, parsed.Chunks, true)
	return docID, err
}

func (a encyclopediaAPI) handleDeleteDoc(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		encyclopediaUnavailable(w)
		return
	}
	claims, ok := operatorClaims(a.authz, w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("docId"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的 docId"})
		return
	}
	body := []byte(fmt.Sprintf(`{"id":%d}`, id))
	executeOperatorWrite(w, r, a.writes, "encyclopedia", "encyclopedia.doc.delete", body, func(ctx context.Context) (operatorwrite.Response, error) {
		if err := a.store.SoftDeleteDoc(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return operatorwrite.Response{}, operatorError(http.StatusNotFound, errors.New("文档不存在"))
		} else if err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
		}
		appendOperatorAudit(a.operators, claims, "encyclopedia.doc.delete", strconv.FormatInt(id, 10))
		return operatorwrite.JSONResponse(http.StatusOK, map[string]any{"deleted": true, "id": id})
	})
}

func (a encyclopediaAPI) handleSearch(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		encyclopediaUnavailable(w)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	topK, _ := strconv.Atoi(r.URL.Query().Get("topK"))
	if topK <= 0 || topK > 12 {
		topK = encyclopedia.DefaultTopK
	}
	res, err := a.store.HybridSearch(r.Context(), q, topK)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type encyclopediaCitationRow struct {
	TraceID    string                  `json:"traceId"`
	MatchID    string                  `json:"matchId"`
	UserID     string                  `json:"userId"`
	Input      string                  `json:"input"`
	RerankUsed bool                    `json:"rerankUsed"`
	Degraded   string                  `json:"degraded,omitempty"`
	Citations  []encyclopedia.CitationRef `json:"citations"`
	CreatedAt  string                  `json:"createdAt"`
}

// handleListCitations 从 agent_traces / interactionLedger 投影最近的足球百科引用轨迹（涵盖比赛房与 lounge 客厅）。
func (a encyclopediaAPI) handleListCitations(w http.ResponseWriter, r *http.Request) {
	matchFilter := strings.TrimSpace(r.URL.Query().Get("matchId"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 30
	}

	matchIDs := make([]string, 0, 16)
	if matchFilter != "" {
		matchIDs = append(matchIDs, matchFilter)
	} else {
		matchIDs = append(matchIDs, matchstate.LoungeMatchID)
		if catalogStore, ok := a.matches.(matchstate.CatalogRepository); ok {
			if summaries, err := catalogStore.PublicMatchCatalog(); err == nil {
				for idx, s := range summaries {
					if idx >= 15 {
						break
					}
					if !matchstate.IsLoungeMatch(s.MatchID) {
						matchIDs = append(matchIDs, s.MatchID)
					}
				}
			}
		}
	}

	rows := make([]encyclopediaCitationRow, 0, limit)
	for _, mid := range matchIDs {
		var traces []companion.Trace
		var err error
		if a.ledger != nil {
			traces, err = listInteractionTraces(r.Context(), a.ledger, mid, 50)
		} else if a.traces != nil {
			traces, err = a.traces.ListTraces(r.Context(), mid, 50)
		}
		if err != nil {
			continue
		}
		for _, tr := range traces {
			for _, tc := range tr.ToolCalls {
				if tc.Name != "encyclopedia.search" {
					continue
				}
				var cits []encyclopedia.CitationRef
				if raw := strings.TrimSpace(tc.Args["citations"]); raw != "" {
					_ = json.Unmarshal([]byte(raw), &cits)
				}
				rows = append(rows, encyclopediaCitationRow{
					TraceID:    tr.ID,
					MatchID:    fallbackString(tr.MatchID, mid),
					UserID:     tr.UserID,
					Input:      tr.Input,
					RerankUsed: tc.Args["rerankUsed"] == "true",
					Degraded:   tc.Args["degraded"],
					Citations:  cits,
					CreatedAt:  tr.CreatedAt.UTC().Format(time.RFC3339),
				})
				break
			}
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		return rows[i].CreatedAt > rows[j].CreatedAt
	})
	if len(rows) > limit {
		rows = rows[:limit]
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": rows})
}

func (a encyclopediaAPI) handleListFeeds(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		encyclopediaUnavailable(w)
		return
	}
	feeds, err := a.store.ListRSSFeeds(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": feeds})
}

func (a encyclopediaAPI) handleToggleFeed(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		encyclopediaUnavailable(w)
		return
	}
	claims, ok := operatorClaims(a.authz, w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("feedId"))
	var payload struct {
		Enabled bool `json:"enabled"`
	}
	body, err := decodeOperatorJSON(w, r, &payload)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON 解析失败"})
		return
	}
	executeOperatorWrite(w, r, a.writes, "encyclopedia", "encyclopedia.feed.toggle", body, func(ctx context.Context) (operatorwrite.Response, error) {
		if err := a.store.SetRSSFeedEnabled(ctx, id, payload.Enabled); errors.Is(err, pgx.ErrNoRows) {
			return operatorwrite.Response{}, operatorError(http.StatusNotFound, errors.New("RSS 源不存在"))
		} else if err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
		}
		appendOperatorAudit(a.operators, claims, "encyclopedia.feed.toggle", fmt.Sprintf("%s=%t", id, payload.Enabled))
		return operatorwrite.JSONResponse(http.StatusOK, map[string]any{"id": id, "enabled": payload.Enabled})
	})
}

func (a encyclopediaAPI) handleFetchFeeds(w http.ResponseWriter, r *http.Request) {
	if a.store == nil || a.rssFetcher == nil {
		encyclopediaUnavailable(w)
		return
	}
	claims, ok := operatorClaims(a.authz, w, r)
	if !ok {
		return
	}
	executeOperatorWrite(w, r, a.writes, "encyclopedia", "encyclopedia.feed.fetch", []byte("{}"), func(ctx context.Context) (operatorwrite.Response, error) {
		report, err := a.rssFetcher.FetchAll(ctx)
		if err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
		}
		appendOperatorAudit(a.operators, claims, "encyclopedia.feed.fetch", fmt.Sprintf("inserted=%d", report.Inserted))
		return operatorwrite.JSONResponse(http.StatusOK, report)
	})
}

func (a encyclopediaAPI) handleListNews(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		encyclopediaUnavailable(w)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := a.store.ListRecentNews(r.Context(), limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a encyclopediaAPI) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"webSearchEnabled": a.webSearch != nil && a.webSearch.Enabled(),
		"embedModel":       a.cfg.EmbeddingModel,
		"rerankModel":      a.cfg.RerankerModel,
		"rerankThreshold":  a.cfg.RerankerThreshold,
	})
}

func (a encyclopediaAPI) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	claims, ok := operatorClaims(a.authz, w, r)
	if !ok {
		return
	}
	var payload struct {
		WebSearchEnabled *bool `json:"webSearchEnabled"`
	}
	body, err := decodeOperatorJSON(w, r, &payload)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON 解析失败"})
		return
	}
	executeOperatorWrite(w, r, a.writes, "encyclopedia", "encyclopedia.settings.update", body, func(_ context.Context) (operatorwrite.Response, error) {
		if payload.WebSearchEnabled != nil && a.webSearch != nil {
			a.webSearch.SetEnabled(*payload.WebSearchEnabled)
		}
		enabled := a.webSearch != nil && a.webSearch.Enabled()
		appendOperatorAudit(a.operators, claims, "encyclopedia.settings.update", fmt.Sprintf("webSearch=%t", enabled))
		return operatorwrite.JSONResponse(http.StatusOK, map[string]any{
			"webSearchEnabled": enabled,
		})
	})
}

func (a encyclopediaAPI) handleListEvals(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		encyclopediaUnavailable(w)
		return
	}
	runs, err := a.store.ListEvalRuns(r.Context(), 30)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": runs})
}

func (a encyclopediaAPI) handleTriggerEval(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		encyclopediaUnavailable(w)
		return
	}
	claims, ok := operatorClaims(a.authz, w, r)
	if !ok {
		return
	}
	var payload struct {
		Suite   string `json:"suite"`
		Queries []struct {
			ID            string   `json:"id"`
			Question      string   `json:"question"`
			ExpectedPaths []string `json:"expectedPaths"`
		} `json:"queries"`
	}
	body, err := decodeOperatorJSON(w, r, &payload)
	if err != nil {
		body = []byte("{}")
	}
	suite := strings.TrimSpace(payload.Suite)
	if suite == "" {
		suite = "encyclopedia-smoke"
	}
	if len(payload.Queries) == 0 {
		// 内置快速冒烟探针，运营台一键可验证检索健康度
		payload.Queries = []struct {
			ID            string   `json:"id"`
			Question      string   `json:"question"`
			ExpectedPaths []string `json:"expectedPaths"`
		}{
			{ID: "smoke-1", Question: "什么是奥林匹克进球？", ExpectedPaths: []string{"角球"}},
			{ID: "smoke-2", Question: "克洛普的高位压迫战术有什么特点？", ExpectedPaths: []string{"高位压迫", "克洛普"}},
			{ID: "smoke-3", Question: "2005年伊斯坦布尔之夜发生了什么？", ExpectedPaths: []string{"伊斯坦布尔"}},
			{ID: "smoke-4", Question: "阿森纳的主场叫什么？", ExpectedPaths: []string{"酋长球场", "阿森纳"}},
		}
	}
	actor := operatorName(claims)
	executeOperatorWrite(w, r, a.writes, "evals", "encyclopedia.eval.run", body, func(ctx context.Context) (operatorwrite.Response, error) {
		runID := fmt.Sprintf("eval-%s-%d", suite, time.Now().UnixMilli())
		total := len(payload.Queries)
		hits := 0
		var rrSum float64
		var failures []map[string]any
		for _, q := range payload.Queries {
			res, err := a.store.HybridSearch(ctx, q.Question, 4)
			matchedRank := 0
			if err == nil {
				for idx, h := range res.Hits {
					for _, exp := range q.ExpectedPaths {
						if strings.Contains(h.SourcePath, exp) || strings.Contains(h.TitlePath, exp) {
							matchedRank = idx + 1
							break
						}
					}
					if matchedRank > 0 {
						break
					}
				}
			}
			if matchedRank > 0 {
				hits++
				rrSum += 1.0 / float64(matchedRank)
			} else {
				failures = append(failures, map[string]any{"id": q.ID, "question": q.Question})
			}
		}
		hitRate := 0.0
		mrr := 0.0
		if total > 0 {
			hitRate = float64(hits) / float64(total)
			mrr = rrSum / float64(total)
		}
		status := "passed"
		if hitRate < 0.95 {
			status = "failed"
		}
		now := time.Now().UTC()
		run := encyclopedia.EvalRun{
			ID:          runID,
			Suite:       suite,
			Status:      status,
			Total:       total,
			Passed:      hits,
			HitAt4:      hitRate,
			MRR:         mrr,
			Details:     map[string]any{"failures": failures},
			TriggeredBy: actor,
			CreatedAt:   now,
			FinishedAt:  &now,
		}
		if err := a.store.SaveEvalRun(ctx, run); err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
		}
		appendOperatorAudit(a.operators, claims, "encyclopedia.eval.run", fmt.Sprintf("%s:%s", suite, status))
		return operatorwrite.JSONResponse(http.StatusOK, run)
	})
}
