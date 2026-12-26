package main

// 人格分片与足球迷生活池版本管理 API + Sleep-time 记忆整合触发口（阶段 3，Q14 裁决）：
//   - traceReadScope（director + auditor）：只读查看人格分片、历史版本与生活池条目；
//   - matchWriteScope（仅 director）：编辑分片、增改生活池、发布/回滚版本、手动触发 Sleep-time 整合；
//   - 所有写操作统一经 operatorClaims 提取实名运营身份、走 executeOperatorWrite 幂等保护，
//     并落 operator_audit 审计记录；发布/回滚后即时失效运行时人格缓存。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"qiuqiu/internal/auth"
	"qiuqiu/internal/config"
	"qiuqiu/internal/memory"
	"qiuqiu/internal/operatorauth"
	"qiuqiu/internal/operatorwrite"
	"qiuqiu/internal/relationship"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type personaAPI struct {
	cfg              *config.Config
	authz            operatorAuthz
	pool             *pgxpool.Pool
	affectiveStore   *memory.AffectiveStore
	writes           *operatorwrite.Service
	operators        operatorauth.Directory
	onPersonaChanged func()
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

func appendOperatorAudit(operators operatorauth.Directory, claims auth.Claims, intent, object string) {
	if operators == nil {
		return
	}
	auditCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := operators.AppendAudit(auditCtx, operatorName(claims), intent, object); err != nil {
		log.Printf("operator audit: append %s for %q: %v", intent, operatorName(claims), err)
	}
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
	claims, ok := operatorClaims(a.authz, w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("fragmentId"))
	var payload struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	body, err := decodeOperatorJSON(w, r, &payload)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON 解析失败"})
		return
	}
	if strings.TrimSpace(payload.Content) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "content 不能为空"})
		return
	}
	actor := operatorName(claims)
	executeOperatorWrite(w, r, a.writes, "persona", "persona.fragment.update", body, func(ctx context.Context) (operatorwrite.Response, error) {
		var updated personaFragmentRow
		err := a.pool.QueryRow(ctx, `
			UPDATE persona_fragments
			SET title = CASE WHEN $2 <> '' THEN $2 ELSE title END,
			    content = $3,
			    version = version + 1,
			    status = 'draft',
			    updated_by = $4,
			    updated_at = now()
			WHERE id = $1
			RETURNING id, section, title, content, version, status, updated_by, updated_at
		`, id, strings.TrimSpace(payload.Title), strings.TrimSpace(payload.Content), actor).
			Scan(&updated.ID, &updated.Section, &updated.Title, &updated.Content, &updated.Version, &updated.Status, &updated.UpdatedBy, &updated.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return operatorwrite.Response{}, operatorError(http.StatusNotFound, errors.New("分片不存在"))
		}
		if err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
		}
		appendOperatorAudit(a.operators, claims, "persona.fragment.update", id)
		return operatorwrite.JSONResponse(http.StatusOK, updated)
	})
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
	claims, ok := operatorClaims(a.authz, w, r)
	if !ok {
		return
	}
	var payload struct {
		Note string `json:"note"`
	}
	body, err := decodeOperatorJSON(w, r, &payload)
	if err != nil {
		body = []byte("{}")
	}
	actor := operatorName(claims)
	executeOperatorWrite(w, r, a.writes, "persona", "persona.version.publish", body, func(ctx context.Context) (operatorwrite.Response, error) {
		tx, err := a.pool.Begin(ctx)
		if err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		var nextVer int
		_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) + 1 FROM persona_versions`).Scan(&nextVer)

		fRows, err := tx.Query(ctx, `SELECT id, section, title, content FROM persona_fragments ORDER BY section, id`)
		if err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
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

		_, err = tx.Exec(ctx, `
			INSERT INTO persona_versions (version, snapshot, note, published_by, published_at)
			VALUES ($1, $2::jsonb, $3, $4, now())
		`, nextVer, string(snapJSON), strings.TrimSpace(payload.Note), actor)
		if err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
		}
		_, _ = tx.Exec(ctx, `UPDATE persona_fragments SET status = 'published', updated_by = $1, updated_at = now()`, actor)
		if err := tx.Commit(ctx); err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
		}
		if a.onPersonaChanged != nil {
			a.onPersonaChanged()
		}
		appendOperatorAudit(a.operators, claims, "persona.version.publish", fmt.Sprintf("v%d", nextVer))
		return operatorwrite.JSONResponse(http.StatusOK, map[string]any{"version": nextVer, "note": payload.Note, "fragments": len(fragments), "publishedBy": actor})
	})
}

func (a personaAPI) handleRollbackVersion(w http.ResponseWriter, r *http.Request) {
	if a.pool == nil {
		a.unavailable(w)
		return
	}
	claims, ok := operatorClaims(a.authz, w, r)
	if !ok {
		return
	}
	ver, err := strconv.Atoi(r.PathValue("version"))
	if err != nil || ver <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的版本号"})
		return
	}
	actor := operatorName(claims)
	body := []byte(fmt.Sprintf(`{"version":%d}`, ver))
	executeOperatorWrite(w, r, a.writes, "persona", "persona.version.rollback", body, func(ctx context.Context) (operatorwrite.Response, error) {
		var snapRaw []byte
		err = a.pool.QueryRow(ctx, `SELECT snapshot FROM persona_versions WHERE version = $1`, ver).Scan(&snapRaw)
		if errors.Is(err, pgx.ErrNoRows) {
			return operatorwrite.Response{}, operatorError(http.StatusNotFound, errors.New("目标版本不存在"))
		}
		if err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
		}
		var snap struct {
			Fragments []struct {
				ID      string `json:"id"`
				Title   string `json:"title"`
				Content string `json:"content"`
			} `json:"fragments"`
		}
		if err := json.Unmarshal(snapRaw, &snap); err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, errors.New("版本快照解析失败"))
		}
		tx, err := a.pool.Begin(ctx)
		if err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		for _, fr := range snap.Fragments {
			_, err := tx.Exec(ctx, `
				UPDATE persona_fragments
				SET title = $2, content = $3, status = 'published', updated_by = $4, updated_at = now()
				WHERE id = $1
			`, fr.ID, fr.Title, fr.Content, actor)
			if err != nil {
				return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
		}
		if a.onPersonaChanged != nil {
			a.onPersonaChanged()
		}
		appendOperatorAudit(a.operators, claims, "persona.version.rollback", fmt.Sprintf("v%d", ver))
		return operatorwrite.JSONResponse(http.StatusOK, map[string]any{"rolledBackTo": ver, "restored": len(snap.Fragments), "updatedBy": actor})
	})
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
	claims, ok := operatorClaims(a.authz, w, r)
	if !ok {
		return
	}
	var payload struct {
		ID       string `json:"id"`
		Category string `json:"category"`
		Text     string `json:"text"`
	}
	body, err := decodeOperatorJSON(w, r, &payload)
	if err != nil {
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
	actor := operatorName(claims)
	executeOperatorWrite(w, r, a.writes, "persona", "persona.lifepool.create", body, func(ctx context.Context) (operatorwrite.Response, error) {
		_, err := a.pool.Exec(ctx, `
			INSERT INTO lifepool_items (id, category, text, enabled, version, updated_by, updated_at)
			VALUES ($1, $2, $3, true, 1, $4, now())
		`, id, cat, text, actor)
		if err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusConflict, err)
		}
		appendOperatorAudit(a.operators, claims, "persona.lifepool.create", id)
		return operatorwrite.JSONResponse(http.StatusOK, relationship.LifePoolItem{ID: id, Category: cat, Text: text, Enabled: true})
	})
}

func (a personaAPI) handleUpdateLifePool(w http.ResponseWriter, r *http.Request) {
	if a.pool == nil {
		a.unavailable(w)
		return
	}
	claims, ok := operatorClaims(a.authz, w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("itemId"))
	var payload struct {
		Text    *string `json:"text"`
		Enabled *bool   `json:"enabled"`
	}
	body, err := decodeOperatorJSON(w, r, &payload)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON 解析失败"})
		return
	}
	if payload.Text != nil && len([]rune(strings.TrimSpace(*payload.Text))) > relationship.LifePoolMaxRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("生活池文本不得超过 %d 字", relationship.LifePoolMaxRunes)})
		return
	}
	actor := operatorName(claims)
	executeOperatorWrite(w, r, a.writes, "persona", "persona.lifepool.update", body, func(ctx context.Context) (operatorwrite.Response, error) {
		var updated relationship.LifePoolItem
		err := a.pool.QueryRow(ctx, `
			UPDATE lifepool_items
			SET text = COALESCE($2, text),
			    enabled = COALESCE($3, enabled),
			    version = version + 1,
			    updated_by = $4,
			    updated_at = now()
			WHERE id = $1
			RETURNING id, category, text, enabled
		`, id, payload.Text, payload.Enabled, actor).Scan(&updated.ID, &updated.Category, &updated.Text, &updated.Enabled)
		if errors.Is(err, pgx.ErrNoRows) {
			return operatorwrite.Response{}, operatorError(http.StatusNotFound, errors.New("条目不存在"))
		}
		if err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
		}
		appendOperatorAudit(a.operators, claims, "persona.lifepool.update", id)
		return operatorwrite.JSONResponse(http.StatusOK, updated)
	})
}

func (a personaAPI) handleConsolidateMemory(w http.ResponseWriter, r *http.Request) {
	if a.affectiveStore == nil {
		a.unavailable(w)
		return
	}
	claims, ok := operatorClaims(a.authz, w, r)
	if !ok {
		return
	}
	executeOperatorWrite(w, r, a.writes, "memory", "memory.consolidate", []byte("{}"), func(ctx context.Context) (operatorwrite.Response, error) {
		rep, err := a.affectiveStore.RunSleepTimeConsolidation(ctx, time.Now().UTC())
		if err != nil {
			return operatorwrite.Response{}, operatorError(http.StatusInternalServerError, err)
		}
		appendOperatorAudit(a.operators, claims, "memory.consolidate", fmt.Sprintf("dedup=%d,sunk=%d", rep.Deduplicated, rep.Sunk))
		return operatorwrite.JSONResponse(http.StatusOK, rep)
	})
}
