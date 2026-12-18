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
)

type Config struct {
	Port                           string
	Environment                    string
	AppToken                       string
	SecondaryAppToken              string
	AuthMode                       string
	SessionSigningKey              string
	AllowedOrigins                 []string
	DatabaseURL                    string
	RedisAddr                      string
	MiMoAPIKey                     string
	MiMoBaseURL                    string
	MiMoModel                      string
	BreezeAPIKey                   string
	BreezeBaseURL                  string
	BreezeTTSModel                 string
	BreezeTTSLanguage              string
	BreezeTTSVoice                 string
	BreezeMaxConcurrency           int
	VoiceStreamingEnabled          bool
	CompanionRealizerTimeoutMS     int
	CompanionRealizerModel         string
	ContextTargetTokens            int
	ContextHardTokens              int
	APISportsAPIKey                string
	APISportsBaseURL               string
	PrivacyRetentionDays           int
	PendingObservationCoordination bool
	FactLedgerPublicReads          bool
	EmbeddingBaseURL               string
	EmbeddingAPIKey                string
	EmbeddingModel                 string
	EmbeddingTimeoutMS             int
	MemoryRecallEnabled            bool
	MemoryRecallTopK               int
	MemoryRecallMaxPerKind         int
	MemoryRecallMinScore           float64
	MemoryRecallRRFK               int
	MemoryRecallVectorWeight       float64
	MemoryRecallLexicalWeight      float64
	MemoryRecallHalfLifeDays       int
	MatchEpisodeTTLDays            int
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
	return &Config{
		Port:                           getEnv("PORT", "8080"),
		Environment:                    environment,
		AppToken:                       strings.TrimSpace(os.Getenv("APP_TOKEN")),
		SecondaryAppToken:              strings.TrimSpace(os.Getenv("APP_TOKEN_SECONDARY")),
		AuthMode:                       authMode,
		SessionSigningKey:              sessionSigningKey,
		AllowedOrigins:                 splitCSV(os.Getenv("ALLOWED_ORIGINS")),
		DatabaseURL:                    getEnv("DATABASE_URL", ""),
		RedisAddr:                      getEnv("REDIS_ADDR", "localhost:6379"),
		MiMoAPIKey:                     getEnv("MIMO_API_KEY", ""),
		MiMoBaseURL:                    getEnv("MIMO_BASE_URL", "https://api.xiaomimimo.com/v1"),
		MiMoModel:                      getEnv("MIMO_MODEL", "mimo-v2.5-pro"),
		BreezeAPIKey:                   strings.TrimSpace(os.Getenv("BREEZE_API_KEY")),
		BreezeBaseURL:                  getEnv("BREEZE_BASE_URL", "https://api.breeze.blue"),
		BreezeTTSModel:                 getEnv("BREEZE_TTS_MODEL", "breeze-tts-2"),
		BreezeTTSLanguage:              getEnv("BREEZE_TTS_LANGUAGE", "zh"),
		BreezeTTSVoice:                 getEnv("BREEZE_TTS_VOICE", "voc_d7fhsuhdaptx"),
		BreezeMaxConcurrency:           getEnvInt("BREEZE_MAX_CONCURRENCY", 2),
		VoiceStreamingEnabled:          getEnvBool("VOICE_STREAMING_ENABLED", true),
		CompanionRealizerTimeoutMS:     getEnvInt("COMPANION_REALIZER_TIMEOUT_MS", 5000),
		CompanionRealizerModel:         strings.TrimSpace(os.Getenv("COMPANION_REALIZER_MODEL")),
		ContextTargetTokens:            getEnvInt("CONTEXT_TARGET_TOKENS", 0),
		ContextHardTokens:              getEnvInt("CONTEXT_HARD_TOKENS", 0),
		APISportsAPIKey:                strings.TrimSpace(os.Getenv("APISPORTS_API_KEY")),
		APISportsBaseURL:               getEnv("APISPORTS_BASE_URL", "https://v3.football.api-sports.io"),
		PrivacyRetentionDays:           getEnvInt("PRIVACY_RETENTION_DAYS", 30),
		PendingObservationCoordination: getEnvBool("PENDING_OBSERVATION_COORDINATION", true),
		FactLedgerPublicReads:          getEnvBool("FACT_LEDGER_PUBLIC_READS", true),
		EmbeddingBaseURL:               strings.TrimSpace(os.Getenv("EMBEDDING_BASE_URL")),
		EmbeddingAPIKey:                strings.TrimSpace(os.Getenv("EMBEDDING_API_KEY")),
		EmbeddingModel:                 strings.TrimSpace(os.Getenv("EMBEDDING_MODEL")),
		EmbeddingTimeoutMS:             getEnvInt("EMBEDDING_TIMEOUT_MS", 3000),
		MemoryRecallEnabled:            getEnvBool("MEMORY_RECALL_ENABLED", true),
		MemoryRecallTopK:               getEnvInt("MEMORY_RECALL_TOP_K", 3),
		MemoryRecallMaxPerKind:         getEnvInt("MEMORY_RECALL_MAX_PER_KIND", 1),
		MemoryRecallMinScore:           getEnvFloat("MEMORY_RECALL_MIN_SCORE", 0.15),
		MemoryRecallRRFK:               getEnvInt("MEMORY_RECALL_RRF_K", 60),
		MemoryRecallVectorWeight:       getEnvFloat("MEMORY_RECALL_VECTOR_WEIGHT", 0.5),
		MemoryRecallLexicalWeight:      getEnvFloat("MEMORY_RECALL_LEXICAL_WEIGHT", 0.5),
		MemoryRecallHalfLifeDays:       getEnvInt("MEMORY_RECALL_HALF_LIFE_DAYS", 30),
		MatchEpisodeTTLDays:            getEnvInt("MATCH_EPISODE_TTL_DAYS", 90),
	}
}

// EmbeddingConfigured reports whether the OpenAI-compatible embedding role has
// enough configuration to make outbound requests. Empty key or model disables
// embeddings without breaking lexical recall.
func (c *Config) EmbeddingConfigured() bool {
	return c != nil && strings.TrimSpace(c.EmbeddingBaseURL) != "" && strings.TrimSpace(c.EmbeddingAPIKey) != "" && strings.TrimSpace(c.EmbeddingModel) != ""
}

func (c *Config) EmbeddingTimeout() time.Duration {
	ms := 3000
	if c != nil && c.EmbeddingTimeoutMS > 0 {
		ms = c.EmbeddingTimeoutMS
	}
	return time.Duration(ms) * time.Millisecond
}

func (c *Config) RedisEnabled() bool {
	return c.RedisAddr != ""
}

func (c *Config) CompanionRealizerTimeout() time.Duration {
	return time.Duration(c.CompanionRealizerTimeoutMS) * time.Millisecond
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
	if c.EmbeddingTimeoutMS == 0 {
		c.EmbeddingTimeoutMS = 3000
	}
	if c.EmbeddingTimeoutMS < 0 {
		return fmt.Errorf("EMBEDDING_TIMEOUT_MS must be greater than zero")
	}
	if c.MemoryRecallTopK <= 0 {
		c.MemoryRecallTopK = 3
	}
	if c.MemoryRecallMaxPerKind <= 0 {
		c.MemoryRecallMaxPerKind = 1
	}
	if c.MemoryRecallRRFK <= 0 {
		c.MemoryRecallRRFK = 60
	}
	if c.MatchEpisodeTTLDays <= 0 {
		c.MatchEpisodeTTLDays = 90
	}
	if c.MemoryRecallHalfLifeDays <= 0 {
		c.MemoryRecallHalfLifeDays = 30
	}
	if c.MemoryRecallMinScore <= 0 {
		c.MemoryRecallMinScore = 0.15
	}
	if c.MemoryRecallVectorWeight <= 0 {
		c.MemoryRecallVectorWeight = 0.5
	}
	if c.MemoryRecallLexicalWeight <= 0 {
		c.MemoryRecallLexicalWeight = 0.5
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

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		n, err := strconv.Atoi(v)
		if err == nil {
			return n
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

func getEnvFloat(key string, fallback float64) float64 {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		parsed, err := strconv.ParseFloat(value, 64)
		if err == nil {
			return parsed
		}
	}
	return fallback
}
