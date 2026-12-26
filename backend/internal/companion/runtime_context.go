package companion

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"qiuqiu/internal/encyclopedia"
	"qiuqiu/internal/memory"
	"qiuqiu/internal/relationship"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PersonaLoader 加载当前已发布的人格分片文本，注入静态系统前缀（KV-Cache 友好）。
type PersonaLoader interface {
	LoadPublishedPersona(ctx context.Context) (string, error)
}

// AffectiveMemorySource 抽象 T0-T4 情感温度记忆运行时接缝。
type AffectiveMemorySource interface {
	ActiveForUser(ctx context.Context, userID string, proactiveOnly bool, limit int, now time.Time) ([]memory.AffectiveMemory, error)
	ReviveByTopic(ctx context.Context, userID, topicKeyword string, now time.Time) (int, error)
	Record(ctx context.Context, m memory.AffectiveMemory, confidence float64) (int64, error)
}

// LifePoolSource 抽象 84 条足球迷生活事件池运行时接缝。
type LifePoolSource interface {
	SelectForTurn(ctx context.Context, userID, sessionID string, inPlay bool, now time.Time) (relationship.LifePoolItem, bool)
}

// DynamicContextRequest 描述一次回合的动态上下文组装参数。
type DynamicContextRequest struct {
	UserID    string
	MatchID   string
	SessionID string
	InPlay    bool
	Proactive bool
	Now       time.Time
}

// DynamicContext 是单回合动态尾段上下文（永远放 user 尾段，绝不破坏静态前缀 KV-Cache）。
type DynamicContext struct {
	AffectiveBlock string
	LifePoolBlock  string
	LifePoolItemID string
}

// RuntimeContextProvider 是球球统一的运行时人格、情感记忆与生活池上下文组装器。
// 供 LLMReplyRealizer、EncyclopediaSynthesizer 与 Agent 共享，消除各条回复链路的孤岛。
type RuntimeContextProvider struct {
	persona   PersonaLoader
	affective AffectiveMemorySource
	lifePool  LifePoolSource

	cacheTTL     time.Duration
	mu           sync.RWMutex
	cachedText   string
	cachedExpiry time.Time
}

func NewRuntimeContextProvider(persona PersonaLoader, affective AffectiveMemorySource, lifePool LifePoolSource) *RuntimeContextProvider {
	return &RuntimeContextProvider{
		persona:   persona,
		affective: affective,
		lifePool:  lifePool,
		cacheTTL:  30 * time.Second,
	}
}

// InvalidatePersonaCache 在运营台发布或回滚人格版本后立即触发，下一回合生效。
func (p *RuntimeContextProvider) InvalidatePersonaCache() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.cachedText = ""
	p.cachedExpiry = time.Time{}
	p.mu.Unlock()
}

// StaticSystemPrefix 组装冻结静态系统前缀：基础人设 + 已发布人格分片 + 外部不可信内容纪律。
func (p *RuntimeContextProvider) StaticSystemPrefix(ctx context.Context, basePrompt string) string {
	base := strings.TrimSpace(basePrompt)
	var parts []string
	if base != "" {
		parts = append(parts, base)
	}
	if p != nil {
		if persona := p.loadPersonaCached(ctx); persona != "" {
			parts = append(parts, "【当前生效人格与互动准则】\n"+persona)
		}
	}
	if !strings.Contains(base, "外部内容安全纪律") {
		parts = append(parts, encyclopedia.ExternalContentDisciplineRule)
	}
	return strings.Join(parts, "\n\n")
}

func (p *RuntimeContextProvider) loadPersonaCached(ctx context.Context) string {
	if p == nil || p.persona == nil {
		return ""
	}
	now := time.Now()
	p.mu.RLock()
	if p.cachedExpiry.After(now) {
		val := p.cachedText
		p.mu.RUnlock()
		return val
	}
	p.mu.RUnlock()

	loadCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	text, err := p.persona.LoadPublishedPersona(loadCtx)
	if err != nil {
		return ""
	}
	text = strings.TrimSpace(text)
	p.mu.Lock()
	p.cachedText = text
	p.cachedExpiry = time.Now().Add(p.cacheTTL)
	p.mu.Unlock()
	return text
}

// BuildDynamicContext 为当前回合组装 T0-T4 情感记忆与足球迷生活池片段：
//   - Proactive == true：严格只取 proactive_allowed=true 的记忆（排除 T0/T4/敏感 T3），且不注入生活池；
//   - InPlay == true：严格禁发生活池（不打断关键赛事）；
//   - 非赛中常规闲聊/日常客厅：至多取 1 条带 7 天冷却、<=65 字的生活池片段。
func (p *RuntimeContextProvider) BuildDynamicContext(ctx context.Context, req DynamicContextRequest) DynamicContext {
	if p == nil || strings.TrimSpace(req.UserID) == "" {
		return DynamicContext{}
	}
	now := req.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var out DynamicContext
	if p.affective != nil {
		memCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		mems, err := p.affective.ActiveForUser(memCtx, req.UserID, req.Proactive, 4, now)
		cancel()
		if err == nil && len(mems) > 0 {
			lines := make([]string, 0, len(mems))
			for _, m := range mems {
				line := strings.TrimSpace(m.Content)
				if line == "" {
					continue
				}
				if m.Topic != "" {
					lines = append(lines, fmt.Sprintf("[%s] %s", m.Topic, line))
				} else {
					lines = append(lines, line)
				}
			}
			if len(lines) > 0 {
				out.AffectiveBlock = strings.Join(lines, "；")
			}
		}
	}
	if p.lifePool != nil && !req.InPlay && !req.Proactive {
		sessionID := strings.TrimSpace(req.SessionID)
		if sessionID == "" {
			sessionID = req.UserID + ":" + req.MatchID + ":" + now.Format("2006-01-02")
		}
		lpCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		if item, ok := p.lifePool.SelectForTurn(lpCtx, req.UserID, sessionID, req.InPlay, now); ok {
			out.LifePoolBlock = item.Text
			out.LifePoolItemID = item.ID
		}
		cancel()
	}
	return out
}

// ObserveUserTurn 在用户发言后执行情感记忆复活与显式偏好/感受记录（尽最大努力，永不阻塞主回复）。
func (p *RuntimeContextProvider) ObserveUserTurn(ctx context.Context, userID string, intent Intent, userText string, now time.Time) {
	if p == nil || p.affective == nil || strings.TrimSpace(userID) == "" {
		return
	}
	text := strings.TrimSpace(userText)
	if text == "" {
		return
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	obsCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	// 1. 尝试按关键词复活已沉底的相关记忆
	if kw := extractAffectiveReviveKeyword(text); kw != "" {
		_, _ = p.affective.ReviveByTopic(obsCtx, userID, kw, now)
	}

	// 2. 捕获用户显式表达的偏好/主队/近况感受，按来源档位受控写入 T1-T2 记忆
	mem, confidence, ok := classifyUserAffectiveNote(userID, intent, text)
	if !ok {
		return
	}
	_, _ = p.affective.Record(obsCtx, mem, confidence)
}

func extractAffectiveReviveKeyword(text string) string {
	cleaned := strings.TrimFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r)
	})
	runes := []rune(cleaned)
	if len(runes) < 2 {
		return ""
	}
	if len(runes) > 12 {
		return string(runes[:12])
	}
	return cleaned
}

func classifyUserAffectiveNote(userID string, intent Intent, text string) (memory.AffectiveMemory, float64, bool) {
	runes := []rune(text)
	if len(runes) < 4 || len(runes) > 160 {
		return memory.AffectiveMemory{}, 0, false
	}
	// 显式稳定偏好（主队/最爱球员/雷区）：豁免衰减
	switch {
	case containsAny(text, "主队", "我是", "最喜欢", "铁杆", "死忠") && containsAny(text, "球迷", "队", "巴萨", "皇马", "阿森纳", "利物浦", "曼城", "曼联", "切尔西", "拜仁", "国米", "米兰", "尤文", "巴黎", "热刺", "多特", "马竞", "梅西", "C罗"):
		return memory.AffectiveMemory{
			UserID:     userID,
			MemoryKind: "semantic",
			Category:   "preference",
			Topic:      "主队偏好",
			Content:    text,
			WarmthTier: 2,
			Importance: 4,
			SourceType: "user_explicit",
		}, 0.95, true
	case containsAny(text, "别提", "别聊", "不想听", "雷区"):
		return memory.AffectiveMemory{
			UserID:      userID,
			MemoryKind:  "semantic",
			Category:    "taboo",
			Topic:       "互动边界",
			Content:     text,
			WarmthTier:  3,
			Importance:  5,
			Sensitivity: "sensitive",
			SourceType:  "user_explicit",
		}, 0.95, true
	case intent == IntentPersonalShare:
		return memory.AffectiveMemory{
			UserID:     userID,
			MemoryKind: "affective",
			Category:   "personal_share",
			Topic:      "近况分享",
			Content:    text,
			WarmthTier: 2,
			Importance: 3,
			SourceType: "user_explicit",
		}, 0.85, true
	}
	return memory.AffectiveMemory{}, 0, false
}

// PostgresPersonaLoader 从 persona_fragments 表加载所有 status='published' 的人格分片。
type PostgresPersonaLoader struct {
	pool *pgxpool.Pool
}

func NewPostgresPersonaLoader(pool *pgxpool.Pool) *PostgresPersonaLoader {
	if pool == nil {
		return nil
	}
	return &PostgresPersonaLoader{pool: pool}
}

func (l *PostgresPersonaLoader) LoadPublishedPersona(ctx context.Context) (string, error) {
	if l == nil || l.pool == nil {
		return "", nil
	}
	rows, err := l.pool.Query(ctx, `
		SELECT section, title, content
		FROM persona_fragments
		WHERE status = 'published'
		ORDER BY section, id
	`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var parts []string
	for rows.Next() {
		var sec, title, content string
		if err := rows.Scan(&sec, &title, &content); err != nil {
			return "", err
		}
		content = strings.TrimSpace(content)
		if content == "" {
			continue
		}
		if strings.TrimSpace(title) != "" {
			parts = append(parts, fmt.Sprintf("- %s：%s", strings.TrimSpace(title), content))
		} else {
			parts = append(parts, "- "+content)
		}
	}
	return strings.Join(parts, "\n"), nil
}
