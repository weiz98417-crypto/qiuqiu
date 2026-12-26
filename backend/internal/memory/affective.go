// affective.go 移植自 personal/voice-chain/agent/memory/affective.mjs（阶段 3，Q7 裁决）：
//   - T0-T4 情感温度分层与来源档位限制（推断<=T1，确认<=T2，用户显式可至 T4）
//   - 按记忆类型区分半衰期（affective/episodic 14天、semantic 30天、procedural 90天）
//   - 稳定偏好豁免（用户显式声明的主队、称呼、雷区、目标不衰减）
//   - 惰性衰减、沉底（< 0.05）与显式回忆复活（>= 0.30）
//   - 主动提及权限门控（ProactiveAllowedFor：T0/T4 与非 normal 的 T3 禁止主动提）
//   - Sleep-time 异步整合（去重合并、沉底标记，零阻塞主对话）
//   - 全写路径接入 privacy.LockUserTx + privacy.CheckDeletionTx，严格遵守删库不变量。
package memory

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"qiuqiu/internal/privacy"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	SinkThreshold     = 0.05
	MaxStrength       = 2.0
	ReviveMinStrength = 0.30
)

var warmthInitialStrength = map[int]float64{
	0: 0.25,
	1: 0.50,
	2: 1.00,
	3: 1.50,
	4: 2.00,
}

var baseHalfLifeDays = map[string]float64{
	"affective":  14,
	"episodic":   14,
	"semantic":   30,
	"procedural": 90,
}

var stableCategories = map[string]bool{
	"goal":       true,
	"constraint": true,
	"taboo":      true,
	"preference": true,
}

type AffectiveMemory struct {
	ID               int64      `json:"id"`
	UserID           string     `json:"userId"`
	MemoryKind       string     `json:"memoryKind"` // affective | episodic | semantic | procedural
	Category         string     `json:"category"`
	Topic            string     `json:"topic"`
	Content          string     `json:"content"`
	WarmthTier       int        `json:"warmthTier"`
	Importance       int        `json:"importance"`
	Strength         float64    `json:"strength"`
	HalfLifeDays     float64    `json:"halfLifeDays"`
	StabilityExempt  bool       `json:"stabilityExempt"`
	ProactiveAllowed bool       `json:"proactiveAllowed"`
	Sensitivity      string     `json:"sensitivity"`
	SourceType       string     `json:"sourceType"`
	EmotionLabel     string     `json:"emotionLabel,omitempty"`
	RecallCount      int        `json:"recallCount"`
	LastRecalledAt   time.Time  `json:"lastRecalledAt"`
	SunkAt           *time.Time `json:"sunkAt,omitempty"`
	CreatedAt        time.Time  `json:"createdAt"`
	UpdatedAt        time.Time  `json:"updatedAt"`
}

func ClampWarmthTier(v int) int {
	if v < 0 {
		return 0
	}
	if v > 4 {
		return 4
	}
	return v
}

// ClampTierForSource 限制来源温度上限：模型推断最高 T1，用户确认最高 T2，显式声明可至 T4。
func ClampTierForSource(tier int, sourceType string) int {
	t := ClampWarmthTier(tier)
	switch sourceType {
	case "user_explicit":
		return t
	case "user_confirmed":
		if t > 2 {
			return 2
		}
		return t
	default:
		if t > 1 {
			return 1
		}
		return t
	}
}

func InitialStrength(warmthTier, importance int) float64 {
	base := warmthInitialStrength[ClampWarmthTier(warmthTier)]
	if importance < 1 {
		importance = 1
	}
	if importance > 5 {
		importance = 5
	}
	val := base * (0.85 + 0.05*float64(importance))
	if val > MaxStrength {
		val = MaxStrength
	}
	return math.Round(val*10000) / 10000
}

func BaseHalfLife(kind string) float64 {
	if hl, ok := baseHalfLifeDays[kind]; ok {
		return hl
	}
	return baseHalfLifeDays["semantic"]
}

func IsStabilityExempt(sourceType string, confidence float64, category string) bool {
	return sourceType == "user_explicit" && confidence >= 0.9 && stableCategories[category]
}

// ProactiveAllowedFor 裁决该记忆是否允许在主动发言中提起：
// T0（琐事）不主动提；T4（私密/伤痛）不主动提；T3 且敏感度非 normal 不主动提。
func ProactiveAllowedFor(warmthTier int, sensitivity string) bool {
	t := ClampWarmthTier(warmthTier)
	if t == 0 || t >= 4 {
		return false
	}
	if sensitivity == "" {
		sensitivity = "normal"
	}
	if t >= 3 && sensitivity != "normal" {
		return false
	}
	return true
}

// CurrentStrength 计算惰性指数衰减后的实时记忆强度：strength(t) = strength * 0.5^(Δ天 / half_life_days)。
func CurrentStrength(m AffectiveMemory, now time.Time) float64 {
	if m.Strength <= 0 {
		return 0
	}
	if m.StabilityExempt {
		return m.Strength
	}
	hl := m.HalfLifeDays
	if hl <= 0 {
		hl = BaseHalfLife(m.MemoryKind)
	}
	ref := m.LastRecalledAt
	if ref.IsZero() {
		ref = m.CreatedAt
	}
	if ref.IsZero() || !now.After(ref) {
		return m.Strength
	}
	days := now.Sub(ref).Hours() / 24.0
	return m.Strength * math.Pow(0.5, days/hl)
}

// RevivedStrength 计算用户显式提及时沉底记忆复活后的强度（不低于 ReviveMinStrength）。
func RevivedStrength(cur float64) float64 {
	next := cur + 0.35
	if next < ReviveMinStrength {
		next = ReviveMinStrength
	}
	if next > MaxStrength {
		next = MaxStrength
	}
	return math.Round(next*10000) / 10000
}

// AffectiveStore 提供基于 Postgres 的情感记忆存储与 Sleep-time 异步整合。
type AffectiveStore struct {
	pool *pgxpool.Pool
}

func OpenAffectiveStore(ctx context.Context, databaseURL string) (*AffectiveStore, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &AffectiveStore{pool: pool}, nil
}

func NewAffectiveStoreFromPool(pool *pgxpool.Pool) *AffectiveStore {
	return &AffectiveStore{pool: pool}
}

func (s *AffectiveStore) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

// Record 在 privacy 用户写屏障保护下写入一条情感记忆。
func (s *AffectiveStore) Record(ctx context.Context, m AffectiveMemory, confidence float64) (int64, error) {
	if strings.TrimSpace(m.UserID) == "" || strings.TrimSpace(m.Content) == "" {
		return 0, fmt.Errorf("user_id and content are required")
	}
	if m.MemoryKind == "" {
		m.MemoryKind = "semantic"
	}
	if m.Sensitivity == "" {
		m.Sensitivity = "normal"
	}
	m.WarmthTier = ClampTierForSource(m.WarmthTier, m.SourceType)
	m.Strength = InitialStrength(m.WarmthTier, m.Importance)
	m.HalfLifeDays = BaseHalfLife(m.MemoryKind)
	m.StabilityExempt = IsStabilityExempt(m.SourceType, confidence, m.Category)
	m.ProactiveAllowed = ProactiveAllowedFor(m.WarmthTier, m.Sensitivity)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := privacy.LockUserTx(ctx, tx, m.UserID); err != nil {
		return 0, err
	}
	if err := privacy.CheckDeletionTx(ctx, tx, m.UserID); err != nil {
		return 0, err
	}

	var id int64
	err = tx.QueryRow(ctx, `
		INSERT INTO user_affective_memories (
			user_id, memory_kind, category, topic, content,
			warmth_tier, importance, strength, half_life_days,
			stability_exempt, proactive_allowed, sensitivity, source_type, emotion_label
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		RETURNING id
	`, m.UserID, m.MemoryKind, m.Category, m.Topic, m.Content,
		m.WarmthTier, m.Importance, m.Strength, m.HalfLifeDays,
		m.StabilityExempt, m.ProactiveAllowed, m.Sensitivity, m.SourceType, m.EmotionLabel).Scan(&id)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return id, nil
}

// ActiveForUser 读取用户当前未沉底、按实时衰减强度降序排列的活跃情感记忆。
func (s *AffectiveStore) ActiveForUser(ctx context.Context, userID string, proactiveOnly bool, limit int, now time.Time) ([]AffectiveMemory, error) {
	if limit <= 0 || limit > 20 {
		limit = 8
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, user_id, memory_kind, category, topic, content,
		       warmth_tier, importance, strength, half_life_days,
		       stability_exempt, proactive_allowed, sensitivity, source_type, emotion_label,
		       recall_count, last_recalled_at, sunk_at, created_at, updated_at
		FROM user_affective_memories
		WHERE user_id = $1 AND sunk_at IS NULL
		ORDER BY updated_at DESC LIMIT 64
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type scored struct {
		mem AffectiveMemory
		cur float64
	}
	var pool []scored
	for rows.Next() {
		var m AffectiveMemory
		if err := rows.Scan(
			&m.ID, &m.UserID, &m.MemoryKind, &m.Category, &m.Topic, &m.Content,
			&m.WarmthTier, &m.Importance, &m.Strength, &m.HalfLifeDays,
			&m.StabilityExempt, &m.ProactiveAllowed, &m.Sensitivity, &m.SourceType, &m.EmotionLabel,
			&m.RecallCount, &m.LastRecalledAt, &m.SunkAt, &m.CreatedAt, &m.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if proactiveOnly && !m.ProactiveAllowed {
			continue
		}
		cur := CurrentStrength(m, now)
		if cur < SinkThreshold {
			continue
		}
		m.Strength = cur
		pool = append(pool, scored{mem: m, cur: cur})
	}
	sort.SliceStable(pool, func(i, j int) bool {
		return pool[i].cur > pool[j].cur
	})
	if len(pool) > limit {
		pool = pool[:limit]
	}
	out := make([]AffectiveMemory, len(pool))
	for i, s := range pool {
		out[i] = s.mem
	}
	return out, nil
}

// ReviveByTopic 当用户显式提起沉底记忆对应话题时，将其复活并重置衰减时钟。
func (s *AffectiveStore) ReviveByTopic(ctx context.Context, userID, topicKeyword string, now time.Time) (int, error) {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(topicKeyword) == "" {
		return 0, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := privacy.LockUserTx(ctx, tx, userID); err != nil {
		return 0, err
	}
	if err := privacy.CheckDeletionTx(ctx, tx, userID); err != nil {
		return 0, err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE user_affective_memories
		SET sunk_at = NULL,
		    strength = GREATEST($3, LEAST($4, strength + 0.35)),
		    recall_count = recall_count + 1,
		    last_recalled_at = $5,
		    updated_at = $5
		WHERE user_id = $1
		  AND (topic ILIKE $2 OR content ILIKE $2)
	`, userID, "%"+strings.TrimSpace(topicKeyword)+"%", ReviveMinStrength, MaxStrength, now)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// SleepTimeReport 是低峰异步记忆整合的统计回执。
type SleepTimeReport struct {
	Scanned      int `json:"scanned"`
	Sunk         int `json:"sunk"`
	Deduplicated int `json:"deduplicated"`
}

// RunSleepTimeConsolidation 执行 Sleep-time 异步整理（移出主对话关键路径）：
//   1. 扫描未沉底条目，将实时衰减强度 < 0.05 的非豁免条目软沉底（sunk_at=now，不物理删）；
//   2. 对同用户、同 category + topic + content 归一化完全重复的条目去重保留较强一条。
func (s *AffectiveStore) RunSleepTimeConsolidation(ctx context.Context, now time.Time) (SleepTimeReport, error) {
	var rep SleepTimeReport
	if s == nil || s.pool == nil {
		return rep, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, user_id, memory_kind, category, topic, content,
		       strength, half_life_days, stability_exempt, last_recalled_at, created_at
		FROM user_affective_memories
		WHERE sunk_at IS NULL
		ORDER BY user_id, updated_at DESC
	`)
	if err != nil {
		return rep, err
	}
	var all []AffectiveMemory
	for rows.Next() {
		var m AffectiveMemory
		if err := rows.Scan(&m.ID, &m.UserID, &m.MemoryKind, &m.Category, &m.Topic, &m.Content,
			&m.Strength, &m.HalfLifeDays, &m.StabilityExempt, &m.LastRecalledAt, &m.CreatedAt); err == nil {
			all = append(all, m)
		}
	}
	rows.Close()
	rep.Scanned = len(all)

	seen := map[string]bool{}
	for _, m := range all {
		sig := strings.ToLower(m.UserID + "|" + m.Category + "|" + strings.TrimSpace(m.Topic) + "|" + strings.TrimSpace(m.Content))
		if seen[sig] {
			if _, err := s.pool.Exec(ctx, `UPDATE user_affective_memories SET sunk_at = $2, updated_at = $2 WHERE id = $1`, m.ID, now); err == nil {
				rep.Deduplicated++
			}
			continue
		}
		seen[sig] = true
		if CurrentStrength(m, now) < SinkThreshold {
			if _, err := s.pool.Exec(ctx, `UPDATE user_affective_memories SET sunk_at = $2, updated_at = $2 WHERE id = $1`, m.ID, now); err == nil {
				rep.Sunk++
			}
		}
	}
	return rep, nil
}
