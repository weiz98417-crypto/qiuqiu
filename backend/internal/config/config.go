package config

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"qiuqiu/internal/ambient"
	"qiuqiu/internal/router"
	"qiuqiu/internal/useraffect"
)

type Config struct {
	Port              string
	Environment       string
	AppToken          string
	SecondaryAppToken string
	AuthMode          string
	SessionSigningKey string
	AllowedOrigins    []string
	DatabaseURL       string
	RedisAddr         string
	MiMoAPIKey        string
	MiMoBaseURL       string
	MiMoModel         string
	MiMoFastModel     string
	MiMoVoice         string
	// BreezeBlue 流式 TTS（小知音色 voc_d7fhsuhdaptx，2026-12-25 现役栈）
	BreezeAPIKey     string
	BreezeBaseURL    string
	BreezeTTSModel   string
	BreezeTTSVoice   string
	BreezeTTSGain    float64
	// 足球百科 RAG 嵌入与精排（默认 SiliconFlow Qwen3-0.6B，1024 维；兼容 Ollama）
	SiliconFlowAPIKey     string
	SiliconFlowBaseURL    string
	EmbeddingAPIKey       string
	RerankerBaseURL       string
	RerankerModel         string
	RerankerAPIKey        string
	RerankerThreshold     float64
	// 跨场次免费实时足球数据源（football-data.org + TheSportsDB）
	FootballDataToken string
	TheSportsDBKey    string
	// MiMo 原生联网搜索热开关（日常/赛前/赛后按需，赛中禁用防剧透）
	WebSearchEnabled bool
	// RSS 自动抓取周期（分钟）；0 表示仅由运营台手动触发
	RSSAutoFetchMinutes int
	// 本地 TTS 腿（tts-supply-switch）：端点留空即本地腿整体不存在
	// （健康探测/三态本地选项随之消失，云 API 现役）。端点形态=OpenAI
	// 兼容 /v1/audio/speech（自托管 Fun-CosyVoice3，见 docs/deploy/local-tts.md）。
	TTSLocalURL                string
	TTSLocalModel              string
	TTSLocalVoice              string
	TTSLocalProbeSeconds       int
	CompanionRealizerTimeoutMS int
	RouterAPIKey               string
	RouterBaseURL              string
	RouterModel                string
	RouterTimeoutMS            int
	APISportsAPIKey            string
	APISportsBaseURL           string
	// 知识检索向量路余弦阈值(agent-internals A3):默认 0.55。
	KnowledgeCosThreshold float64
	// 自动托管稳定窗(auto-hosting,ADR-0024):provisional 事实自动确认前
	// 需停留的秒数;0=禁用自动确认,默认 30。
	AutoConfirmWindowSeconds int
	// 语义记忆（openspec/changes/semantic-memory）：端点留空即整体停用
	//（行为=现状 contains 单路）；本地 Ollama 形态见 deploy/.env.example。
	EmbeddingBaseURL string
	EmbeddingModel   string
	// 召回时序衰减（memory-recall-fusion）：向量路 weight=cosine×exp(-age/τ)，
	// 天数 ≤0 关闭。
	RecallDecayDays int
	// 知识域（openspec/changes/knowledge-rag，ADR-0017）：策展条目目录，
	// 留空即停用 knowledge_question 的实质回答。
	KnowledgeDir                   string
	DeletionRegistryDir            string
	PrivacyRetentionDays           int
	PendingObservationCoordination bool
	FactLedgerPublicReads          bool
	// 气氛旁路（openspec/changes/ambient-audio-observation）：SenseVoice AED
	// sidecar 端点，留空即整体停用（旁路静默消失，主链路无感）；pr tier 指向
	// cmd/ambient-fake 假 sidecar。
	AmbientAEDURL       string
	AmbientAEDTimeoutMS int
	// 轮次检测 sidecar（openspec/changes/voice-turn-detection 决策 c）：LiveKit
	// EOU 多语版本地推理服务（backend/cmd/turn-sidecar），端点留空即 model
	// 插槽降级——turn_query 一律回 isComplete:null，客户端下探静默档。
	TurnSidecarURL       string
	TurnSidecarTimeoutMS int
	// 用户语音情绪旁路（openspec/changes/user-voice-affect 波1）：voice-input
	// sidecar（SenseVoice）端点，留空即旁路整体停用；宪法线——情绪信号永不
	// 进比赛事实账本，只落语音 trace 观测。
	UserAffectURL           string
	UserAffectTimeoutMS     int
	UserAffectMinConfidence float64
	// useraffect 偏置开关（policy-bits C2）：观测先行（4.4），信号非零分布
	// 确认后开；关 = 偏置载荷不上话轮，行为与现状逐字节一致。
	UserAffectPolicyBias bool
	// 画像巩固（openspec/changes/portrait-maintenance 阶段二）：条目 ValidFrom
	// 超过 PortraitDecayDays 天未被更新主张续期 → Reflection 尾部扫描软封口
	// （valid_to=now，永不物理删）；<=0 关闭衰减。
	PortraitDecayDays int
	// 可遮蔽的 Memobase 合成槽（CSV，"topic/subTopic"）：判定器输出
	// shadowSlots 时按此清单过滤，墓碑 overlay 让 ResolvePortrait 每次读取
	// 都遮蔽合成条目（不怕 Memobase 重提取）。
	PortraitShadowSlots         []string
	MemobaseURL                 string
	MemobaseToken               string
	MemobaseExtractionTimeoutMS int
	MemobaseFlushTimeoutMS      int
	// ADR-0010: HS256 secret for the console human auth channel. Required
	// once any operator password account exists (enforced at login).
	JWTSecret string
}

func Load() *Config {
	environment := getEnv("APP_ENV", "development")
	authMode := strings.TrimSpace(os.Getenv("AUTH_MODE"))
	if authMode == "" {
		if strings.EqualFold(environment, "production") {
			authMode = "session"
		} else {
			authMode = "dual"
		}
	}
	sessionSigningKey := strings.TrimSpace(os.Getenv("SESSION_SIGNING_KEY"))
	if sessionSigningKey == "" && !strings.EqualFold(environment, "production") {
		sessionSigningKey = developmentSessionSigningKey()
	}
	// ADR-0009 intent router: the ROUTER_* env contract is owned by the
	// router package (ROUTER_API_KEY falls back to MIMO_API_KEY; both unset
	// keeps the layer disabled entirely — CI/evals behaviour is unchanged).
	routerConfig := router.NewConfig(os.Getenv)
	return &Config{
		Port:                       getEnv("PORT", "8080"),
		Environment:                environment,
		AppToken:                   strings.TrimSpace(os.Getenv("APP_TOKEN")),
		SecondaryAppToken:          strings.TrimSpace(os.Getenv("APP_TOKEN_SECONDARY")),
		AuthMode:                   authMode,
		SessionSigningKey:          sessionSigningKey,
		AllowedOrigins:             splitCSV(os.Getenv("ALLOWED_ORIGINS")),
		DatabaseURL:                getEnv("DATABASE_URL", ""),
		RedisAddr:                  getEnv("REDIS_ADDR", "localhost:6379"),
		MiMoAPIKey:                 getEnv("MIMO_API_KEY", ""),
		MiMoBaseURL:                getEnv("MIMO_BASE_URL", "https://api.xiaomimimo.com/v1"),
		MiMoModel:                  getEnv("MIMO_MODEL", "mimo-v2.6-pro-ultraspeed"),
		MiMoFastModel:              getEnv("MIMO_FAST_MODEL", "mimo-v2.6-flash"),
		BreezeAPIKey:               strings.TrimSpace(os.Getenv("BREEZE_API_KEY")),
		BreezeBaseURL:              getEnv("BREEZE_BASE_URL", "https://api.breeze.blue"),
		BreezeTTSModel:             getEnv("BREEZE_TTS_MODEL", "breeze-tts-2"),
		BreezeTTSVoice:             getEnv("BREEZE_TTS_VOICE", "voc_d7fhsuhdaptx"),
		BreezeTTSGain:              getEnvFloat("BREEZE_TTS_GAIN", 2.5),
		SiliconFlowAPIKey:          strings.TrimSpace(os.Getenv("SILICONFLOW_API_KEY")),
		SiliconFlowBaseURL:         getEnv("SILICONFLOW_BASE_URL", "https://api.siliconflow.cn/v1"),
		TTSLocalURL:                strings.TrimSpace(getEnv("QIUQIU_TTS_LOCAL_URL", "")),
		TTSLocalModel:              strings.TrimSpace(getEnv("QIUQIU_TTS_LOCAL_MODEL", "")),
		TTSLocalVoice:              strings.TrimSpace(getEnv("QIUQIU_TTS_LOCAL_VOICE", "")),
		TTSLocalProbeSeconds:       getEnvInt("QIUQIU_TTS_LOCAL_PROBE_SECONDS", 30),
		EmbeddingBaseURL:           strings.TrimSpace(getEnv("EMBEDDING_BASE_URL", getEnv("SILICONFLOW_BASE_URL", ""))),
		EmbeddingModel:             getEnv("EMBEDDING_MODEL", "Qwen/Qwen3-Embedding-0.6B"),
		EmbeddingAPIKey:            strings.TrimSpace(getEnv("EMBEDDING_API_KEY", os.Getenv("SILICONFLOW_API_KEY"))),
		RerankerBaseURL:            strings.TrimSpace(getEnv("RERANKER_BASE_URL", getEnv("SILICONFLOW_BASE_URL", "https://api.siliconflow.cn/v1"))),
		RerankerModel:              getEnv("RERANKER_MODEL", "Qwen/Qwen3-Reranker-0.6B"),
		RerankerAPIKey:             strings.TrimSpace(getEnv("RERANKER_API_KEY", os.Getenv("SILICONFLOW_API_KEY"))),
		RerankerThreshold:          getEnvFloat("RERANKER_THRESHOLD", 0.2),
		FootballDataToken:          strings.TrimSpace(os.Getenv("FOOTBALL_DATA_TOKEN")),
		TheSportsDBKey:             getEnv("THESPORTSDB_KEY", "123"),
		WebSearchEnabled:           getEnvBool("WEB_SEARCH_ENABLED", true),
		RSSAutoFetchMinutes:        getEnvInt("RSS_AUTO_FETCH_MINUTES", 0),
		RecallDecayDays:            getEnvInt("RECALL_DECAY_DAYS", 14),
		KnowledgeDir:               strings.TrimSpace(getEnv("KNOWLEDGE_DIR", "")),
		DeletionRegistryDir:        strings.TrimSpace(getEnv("QIUQIU_DELETION_REGISTRY_DIR", "")),
		MiMoVoice:                  getEnv("MIMO_VOICE", "冰糖"),
		CompanionRealizerTimeoutMS: getEnvInt("COMPANION_REALIZER_TIMEOUT_MS", 5000),
		RouterAPIKey:               routerConfig.APIKey,
		RouterBaseURL:              routerConfig.BaseURL,
		RouterModel:                routerConfig.Model,
		RouterTimeoutMS:            int(routerConfig.Timeout / time.Millisecond),
		APISportsAPIKey:            strings.TrimSpace(os.Getenv("APISPORTS_API_KEY")),
		APISportsBaseURL:           getEnv("APISPORTS_BASE_URL", "https://v3.football.api-sports.io"),
		AutoConfirmWindowSeconds:   getEnvInt("QIUQIU_AUTOCONFIRM_WINDOW_SECONDS", 30),
		// 知识检索向量路余弦阈值(agent-internals A3):默认 0.55。
		KnowledgeCosThreshold:          getEnvFloat("QIUQIU_KNOWLEDGE_COS_THRESHOLD", 0.55),
		PrivacyRetentionDays:           getEnvInt("PRIVACY_RETENTION_DAYS", 30),
		PendingObservationCoordination: getEnvBool("PENDING_OBSERVATION_COORDINATION", true),
		FactLedgerPublicReads:          getEnvBool("FACT_LEDGER_PUBLIC_READS", true),
		AmbientAEDURL:                  strings.TrimSpace(getEnv("AMBIENT_AED_URL", "")),
		AmbientAEDTimeoutMS:            getEnvInt("AMBIENT_AED_TIMEOUT_MS", 500),
		TurnSidecarURL:                 strings.TrimSpace(getEnv("QIUQIU_TURN_SIDECAR_URL", "")),
		TurnSidecarTimeoutMS:           getEnvInt("QIUQIU_TURN_SIDECAR_TIMEOUT_MS", 500),
		UserAffectURL:                  strings.TrimSpace(getEnv("QIUQIU_USER_AFFECT_URL", "")),
		UserAffectTimeoutMS:            getEnvInt("QIUQIU_USER_AFFECT_TIMEOUT_MS", 2000),
		UserAffectMinConfidence:        getEnvFloat("QIUQIU_USER_AFFECT_MIN_CONFIDENCE", 0.55),
		// useraffect 偏置开关（policy-bits C2 4.5，默认关）：观测先行——
		// 信号分布非零确认后再开。关 = 偏置载荷不上话轮，policy 行为与
		// 现状逐字节一致。
		UserAffectPolicyBias:        getEnvBool("QIUQIU_USER_AFFECT_POLICY_BIAS", false),
		PortraitDecayDays:           getEnvInt("PORTRAIT_DECAY_DAYS", 90),
		PortraitShadowSlots:         splitCSV(getEnv("PORTRAIT_SHADOW_SLOTS", "basic_info/favorite_team,basic_info/favorite_player")),
		MemobaseURL:                 getOptionalEnv("MEMOBASE_URL", "http://localhost:8019"),
		MemobaseToken:               strings.TrimSpace(os.Getenv("MEMOBASE_TOKEN")),
		MemobaseExtractionTimeoutMS: getEnvInt("MEMOBASE_EXTRACTION_TIMEOUT_MS", 10000),
		MemobaseFlushTimeoutMS:      getEnvInt("MEMOBASE_FLUSH_TIMEOUT_MS", 120000),
		JWTSecret:                   strings.TrimSpace(os.Getenv("QIUQIU_JWT_SECRET")),
	}
}

func (c *Config) RedisEnabled() bool {
	return c.RedisAddr != ""
}

func (c *Config) CompanionRealizerTimeout() time.Duration {
	return time.Duration(c.CompanionRealizerTimeoutMS) * time.Millisecond
}

func (c *Config) MemobaseExtractionTimeout() time.Duration {
	return time.Duration(c.MemobaseExtractionTimeoutMS) * time.Millisecond
}

func (c *Config) MemobaseFlushTimeout() time.Duration {
	return time.Duration(c.MemobaseFlushTimeoutMS) * time.Millisecond
}

// AmbientAEDTimeout 返回气氛旁路的 sidecar 调用预算（design.md：超时短，
// 如 500ms）；非正数回退默认值，配置错误不让旁路失去边界。
func (c *Config) AmbientAEDTimeout() time.Duration {
	if c.AmbientAEDTimeoutMS <= 0 {
		return ambient.DefaultTimeout
	}
	return time.Duration(c.AmbientAEDTimeoutMS) * time.Millisecond
}

// UserAffectTimeout 返回用户语音情绪旁路的 sidecar 调用预算；非正数回退
// 默认值（useraffect.DefaultTimeout）。
func (c *Config) UserAffectTimeout() time.Duration {
	if c.UserAffectTimeoutMS <= 0 {
		return useraffect.DefaultTimeout
	}
	return time.Duration(c.UserAffectTimeoutMS) * time.Millisecond
}

// TurnSidecarTimeout 返回轮次检测 sidecar 的调用预算：提前问窗口是静默
// 600ms 到生效阈值，500ms 起的短超时保证结论赶不回时客户端按超时下探
// 静默档；非正数回退默认值，配置错误不让判定链失去边界。
func (c *Config) TurnSidecarTimeout() time.Duration {
	if c.TurnSidecarTimeoutMS <= 0 {
		return 500 * time.Millisecond
	}
	return time.Duration(c.TurnSidecarTimeoutMS) * time.Millisecond
}

func (c *Config) WSReadLimit() int64 {
	return 1 << 20 // 1MB: enough for a 15-second 16kHz mono voice turn.
}

func (c *Config) WSWriteTimeout() int {
	return 10 // seconds
}

func (c *Config) WSReadTimeout() int {
	return 60 // seconds
}

func (c *Config) MaxConnsPerIP() int {
	return 5
}

func (c *Config) Validate() error {
	if c.CompanionRealizerTimeoutMS == 0 {
		c.CompanionRealizerTimeoutMS = 5000
	}
	if c.CompanionRealizerTimeoutMS < 0 || c.CompanionRealizerTimeoutMS > 10000 {
		return fmt.Errorf("COMPANION_REALIZER_TIMEOUT_MS must be between 1 and 10000")
	}
	if c.PrivacyRetentionDays == 0 {
		c.PrivacyRetentionDays = 30
	}
	if c.PrivacyRetentionDays < 0 {
		return fmt.Errorf("PRIVACY_RETENTION_DAYS must be greater than zero")
	}
	if strings.EqualFold(c.Environment, "production") {
		if strings.TrimSpace(c.AppToken) == "" {
			return fmt.Errorf("APP_TOKEN is required when APP_ENV=production")
		}
		if strings.TrimSpace(c.MiMoAPIKey) == "" {
			return fmt.Errorf("MIMO_API_KEY is required when APP_ENV=production")
		}
		if strings.TrimSpace(c.SessionSigningKey) == "" {
			return fmt.Errorf("SESSION_SIGNING_KEY is required when APP_ENV=production")
		}
		if len(strings.TrimSpace(c.SessionSigningKey)) < 32 {
			return fmt.Errorf("SESSION_SIGNING_KEY must be at least 32 characters")
		}
		databaseURL, err := url.Parse(strings.TrimSpace(c.DatabaseURL))
		if err != nil || databaseURL.Scheme != "postgres" && databaseURL.Scheme != "postgresql" || databaseURL.Host == "" {
			return fmt.Errorf("DATABASE_URL must be a postgres URL when APP_ENV=production")
		}
		if len(strings.TrimSpace(c.JWTSecret)) < 32 {
			return fmt.Errorf("QIUQIU_JWT_SECRET must be at least 32 characters when APP_ENV=production")
		}
		if strings.TrimSpace(c.KnowledgeDir) == "" {
			return fmt.Errorf("KNOWLEDGE_DIR is required when APP_ENV=production")
		}
		if strings.TrimSpace(c.DeletionRegistryDir) == "" {
			return fmt.Errorf("QIUQIU_DELETION_REGISTRY_DIR is required when APP_ENV=production")
		}
		if len(c.AllowedOrigins) == 0 {
			return fmt.Errorf("ALLOWED_ORIGINS is required when APP_ENV=production")
		}
		for _, origin := range c.AllowedOrigins {
			parsedOrigin, parseErr := url.Parse(strings.TrimSpace(origin))
			if parseErr != nil || parsedOrigin.Scheme != "http" && parsedOrigin.Scheme != "https" || parsedOrigin.Host == "" || parsedOrigin.Path != "" && parsedOrigin.Path != "/" || parsedOrigin.RawQuery != "" || parsedOrigin.Fragment != "" || parsedOrigin.User != nil {
				return fmt.Errorf("ALLOWED_ORIGINS contains an invalid origin")
			}
		}
	}
	return nil
}

func (c *Config) SessionAuthRequired() bool {
	if strings.EqualFold(c.Environment, "production") {
		return true
	}
	mode := strings.ToLower(strings.TrimSpace(c.AuthMode))
	return mode == "session"
}

func (c *Config) LegacyAuthAllowed() bool {
	if strings.EqualFold(c.Environment, "production") {
		return false
	}
	mode := strings.ToLower(strings.TrimSpace(c.AuthMode))
	if mode == "legacy" || mode == "dual" {
		return true
	}
	return mode == ""
}

func (c *Config) OperatorTokenMatches(token string) bool {
	token = strings.TrimSpace(token)
	if token == "" {
		return false
	}
	matched := 0
	for _, configured := range []string{c.AppToken, c.SecondaryAppToken} {
		if configured != "" && len(token) == len(configured) {
			matched |= subtle.ConstantTimeCompare([]byte(token), []byte(configured))
		}
	}
	return matched == 1
}

func developmentSessionSigningKey() string {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err == nil {
		return base64.RawURLEncoding.EncodeToString(key)
	}
	return ""
}

func (c *Config) OriginAllowed(origin string) bool {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return false
	}
	if !strings.EqualFold(c.Environment, "production") && isLoopbackHost(parsed.Hostname()) {
		return true
	}
	normalized := strings.TrimRight(origin, "/")
	for _, allowed := range c.AllowedOrigins {
		if normalized == strings.TrimRight(allowed, "/") {
			return true
		}
	}
	return false
}

func (c *Config) OriginAllowedForHost(origin, requestHost string) bool {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err == nil && parsed.Scheme != "" && strings.EqualFold(parsed.Host, strings.TrimSpace(requestHost)) {
		return true
	}
	return c.OriginAllowed(origin)
}

func isLoopbackHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func splitCSV(value string) []string {
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getOptionalEnv(key, fallback string) string {
	if value, exists := os.LookupEnv(key); exists {
		return strings.TrimSpace(value)
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		n, err := strconv.Atoi(v)
		if err == nil {
			return n
		}
	}
	return fallback
}

func getEnvFloat(key string, fallback float64) float64 {
	if v := os.Getenv(key); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err == nil {
			return f
		}
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err == nil {
			return parsed
		}
	}
	return fallback
}
