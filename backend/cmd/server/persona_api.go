package main

// 人格分片与足球迷生活池版本管理 API + Sleep-time 记忆整合触发口（阶段 3，Q14 裁决）：
//   - traceReadScope（director + auditor）：只读查看人格分片、历史版本与生活池条目；
//   - matchWriteScope（仅 director）：编辑分片、增改生活池、发布/回滚版本、手动触发 Sleep-time 整合。

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"qiuqiu/internal/config"
	"qiuqiu/internal/memory"
	"qiuqiu/internal/relationship"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type personaAPI struct {
	cfg            *config.Config
	authz          operatorAuthz
	pool           *pgxpool.Pool
	affectiveStore *memory.AffectiveStore
}

type personaFragmentRow struct {
	ID        string    `json:"id"`
	Section   string    `json:"section"`
	Title     string    `json:"title"`
	Content   string    `json:"content"`
	Version   int       `json:"version"`
	Status    string    `json:"status"`
	UpdatedBy string    `json:"updatedBy"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type personaVersionRow struct {
	Version     int            `json:"version"`
	Snapshot    map[string]any `json:"snapshot"`
	Note        string         `json:"note"`
	PublishedBy string         `json:"publishedBy"`
	PublishedAt time.Time      `json:"publishedAt"`
}

func handlePersonaAPI(deps personaAPI) http.HandlerFunc {
	return mountRoutes(deps.cfg, deps.authz, []route{
		{method: http.MethodGet, pattern: "/api/console/persona/fragments", scope: traceReadScope, handler: deps.handleListFragments},
		{method: http.MethodPut, pattern: "/api/console/persona/fragments/{fragmentId}", scope: matchWriteScope, handler: deps.handleUpdateFragment},
		{method: http.MethodGet, pattern: "/api/console/persona/versions", scope: traceReadScope, handler: deps.handleListVersions},
		{method: http.MethodPost, pattern: "/api/console/persona/versions/publish", scope: matchWriteScope, handler: deps.handlePublishVersion},
		{method: http.MethodPost, pattern: "/api/console/persona/versions/{version}/rollback", scope: matchWriteScope, handler: deps.handleRollbackVersion},
		{method: http.MethodGet, pattern: "/api/console/persona/lifepool", scope: traceReadScope, handler: deps.handleListLifePool},
		{method: http.MethodPost, pattern: "/api/console/persona/lifepool", scope: matchWriteScope, handler: deps.handleCreateLifePool},
		{method: http.MethodPut, pattern: "/api/console/persona/lifepool/{itemId}", scope: matchWriteScope, handler: deps.handleUpdateLifePool},
		{method: http.MethodPost, pattern: "/api/console/memory/consolidate", scope: matchWriteScope, handler: deps.handleConsolidateMemory},
	})
}

func (a personaAPI) unavailable(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "人格与生活池管理需要持久化数据库（DATABASE_URL）"})
}

func (a personaAPI) handleListFragments(w http.ResponseWriter, r *http.Request) {
	if a.pool == nil {
		a.unavailable(w)
		return
	}
	rows, err := a.pool.Query(r.Context(), `
		SELECT id, section, title, content, version, status, updated_by, updated_at
		FROM persona_fragments ORDER BY section, id
	`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer rows.Close()
	var list []personaFragmentRow
	for rows.Next() {
		var row personaFragmentRow
		if err := rows.Scan(&row.ID, &row.Section, &row.Title, &row.Content, &row.Version, &row.Status, &row.UpdatedBy, &row.UpdatedAt); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		list = append(list, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

func (a personaAPI) handleUpdateFragment(w http.ResponseWriter, r *http.Request) {
	if a.pool == nil {
		a.unavailable(w)
		return
	}
	id := strings.TrimSpace(r.PathValue("fragmentId"))
	var payload struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON 解析失败"})
		return
	}
	if strings.TrimSpace(payload.Content) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "content 不能为空"})
		return
	}
	var updated personaFragmentRow
	err := a.pool.QueryRow(r.Context(), `
		UPDATE persona_fragments
		SET title = CASE WHEN $2 <> '' THEN $2 ELSE title END,
		    content = $3,
		    version = version + 1,
		    status = 'draft',
		    updated_by = 'director',
		    updated_at = now()
		WHERE id = $1
		RETURNING id, section, title, content, version, status, updated_by, updated_at
	`, id, strings.TrimSpace(payload.Title), strings.TrimSpace(payload.Content)).
		Scan(&updated.ID, &updated.Section, &updated.Title, &updated.Content, &updated.Version, &updated.Status, &updated.UpdatedBy, &updated.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "分片不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (a personaAPI) handleListVersions(w http.ResponseWriter, r *http.Request) {
	if a.pool == nil {
		a.unavailable(w)
		return
	}
	rows, err := a.pool.Query(r.Context(), `
		SELECT version, snapshot, note, published_by, published_at
		FROM persona_versions ORDER BY version DESC LIMIT 30
	`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer rows.Close()
	var list []personaVersionRow
	for rows.Next() {
		var row personaVersionRow
		var raw []byte
		if err := rows.Scan(&row.Version, &raw, &row.Note, &row.PublishedBy, &row.PublishedAt); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		_ = json.Unmarshal(raw, &row.Snapshot)
		list = append(list, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

func (a personaAPI) handlePublishVersion(w http.ResponseWriter, r *http.Request) {
	if a.pool == nil {
		a.unavailable(w)
		return
	}
	var payload struct {
		Note string `json:"note"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&payload)

	tx, err := a.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var nextVer int
	_ = tx.QueryRow(r.Context(), `SELECT COALESCE(MAX(version), 0) + 1 FROM persona_versions`).Scan(&nextVer)

	fRows, err := tx.Query(r.Context(), `SELECT id, section, title, content FROM persona_fragments ORDER BY section, id`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	var fragments []map[string]string
	for fRows.Next() {
		var id, sec, title, content string
		if fRows.Scan(&id, &sec, &title, &content) == nil {
			fragments = append(fragments, map[string]string{"id": id, "section": sec, "title": title, "content": content})
		}
	}
	fRows.Close()

	snap := map[string]any{"fragments": fragments}
	snapJSON, _ := json.Marshal(snap)

	_, err = tx.Exec(r.Context(), `
		INSERT INTO persona_versions (version, snapshot, note, published_by, published_at)
		VALUES ($1, $2::jsonb, $3, 'director', now())
	`, nextVer, string(snapJSON), strings.TrimSpace(payload.Note))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	_, _ = tx.Exec(r.Context(), `UPDATE persona_fragments SET status = 'published', updated_at = now()`)
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": nextVer, "note": payload.Note, "fragments": len(fragments)})
}

func (a personaAPI) handleRollbackVersion(w http.ResponseWriter, r *http.Request) {
	if a.pool == nil {
		a.unavailable(w)
		return
	}
	ver, err := strconv.Atoi(r.PathValue("version"))
	if err != nil || ver <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的版本号"})
		return
	}
	var snapRaw []byte
	err = a.pool.QueryRow(r.Context(), `SELECT snapshot FROM persona_versions WHERE version = $1`, ver).Scan(&snapRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "目标版本不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	var snap struct {
		Fragments []struct {
			ID      string `json:"id"`
			Title   string `json:"title"`
			Content string `json:"content"`
		} `json:"fragments"`
	}
	if err := json.Unmarshal(snapRaw, &snap); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "版本快照解析失败"})
		return
	}
	tx, err := a.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	for _, fr := range snap.Fragments {
		_, err := tx.Exec(r.Context(), `
			UPDATE persona_fragments
			SET title = $2, content = $3, status = 'published', updated_by = 'rollback', updated_at = now()
			WHERE id = $1
		`, fr.ID, fr.Title, fr.Content)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rolledBackTo": ver, "restored": len(snap.Fragments)})
}

func (a personaAPI) handleListLifePool(w http.ResponseWriter, r *http.Request) {
	if a.pool == nil {
		a.unavailable(w)
		return
	}
	rows, err := a.pool.Query(r.Context(), `
		SELECT id, category, text, enabled FROM lifepool_items ORDER BY id
	`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer rows.Close()
	var list []relationship.LifePoolItem
	for rows.Next() {
		var it relationship.LifePoolItem
		if rows.Scan(&it.ID, &it.Category, &it.Text, &it.Enabled) == nil {
			list = append(list, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

func (a personaAPI) handleCreateLifePool(w http.ResponseWriter, r *http.Request) {
	if a.pool == nil {
		a.unavailable(w)
		return
	}
	var payload struct {
		ID       string `json:"id"`
		Category string `json:"category"`
		Text     string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON 解析失败"})
		return
	}
	text := strings.TrimSpace(payload.Text)
	if text == "" || len([]rune(text)) > relationship.LifePoolMaxRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("生活池文本不能为空且不得超过 %d 字", relationship.LifePoolMaxRunes)})
		return
	}
	id := strings.TrimSpace(payload.ID)
	if id == "" {
		id = fmt.Sprintf("lp-custom-%d", time.Now().UnixMilli())
	}
	cat := strings.TrimSpace(payload.Category)
	if cat == "" {
		cat = "watch_routine"
	}
	_, err := a.pool.Exec(r.Context(), `
		INSERT INTO lifepool_items (id, category, text, enabled, version, updated_by, updated_at)
		VALUES ($1, $2, $3, true, 1, 'director', now())
	`, id, cat, text)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, relationship.LifePoolItem{ID: id, Category: cat, Text: text, Enabled: true})
}

func (a personaAPI) handleUpdateLifePool(w http.ResponseWriter, r *http.Request) {
	if a.pool == nil {
		a.unavailable(w)
		return
	}
	id := strings.TrimSpace(r.PathValue("itemId"))
	var payload struct {
		Text    *string `json:"text"`
		Enabled *bool   `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON 解析失败"})
		return
	}
	if payload.Text != nil && len([]rune(strings.TrimSpace(*payload.Text))) > relationship.LifePoolMaxRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("生活池文本不得超过 %d 字", relationship.LifePoolMaxRunes)})
		return
	}
	var updated relationship.LifePoolItem
	err := a.pool.QueryRow(r.Context(), `
		UPDATE lifepool_items
		SET text = COALESCE($2, text),
		    enabled = COALESCE($3, enabled),
		    version = version + 1,
		    updated_by = 'director',
		    updated_at = now()
		WHERE id = $1
		RETURNING id, category, text, enabled
	`, id, payload.Text, payload.Enabled).Scan(&updated.ID, &updated.Category, &updated.Text, &updated.Enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "条目不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (a personaAPI) handleConsolidateMemory(w http.ResponseWriter, r *http.Request) {
	if a.affectiveStore == nil {
		a.unavailable(w)
		return
	}
	rep, err := a.affectiveStore.RunSleepTimeConsolidation(r.Context(), time.Now().UTC())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, rep)
}
