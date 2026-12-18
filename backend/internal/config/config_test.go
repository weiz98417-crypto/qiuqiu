package config

import (
	"testing"
	"time"
)

func TestCompanionRealizerTimeoutDefaultsToFiveSecondsAndCanBeConfigured(t *testing.T) {
	t.Setenv("COMPANION_REALIZER_TIMEOUT_MS", "")
	if got := Load().CompanionRealizerTimeout(); got != 5*time.Second {
		t.Fatalf("default companion realizer timeout = %s, want 5s", got)
	}

	t.Setenv("COMPANION_REALIZER_TIMEOUT_MS", "7500")
	if got := Load().CompanionRealizerTimeout(); got != 7500*time.Millisecond {
		t.Fatalf("configured companion realizer timeout = %s, want 7.5s", got)
	}
}

func TestCompanionRealizerTimeoutCannotExceedHTTPClientTimeout(t *testing.T) {
	cfg := &Config{CompanionRealizerTimeoutMS: 10001}
	if err := cfg.Validate(); err == nil {
		t.Fatal("companion realizer timeout above the HTTP client limit should fail validation")
	}
}

func TestPendingObservationCoordinationDefaultsOnAndCanBeDisabled(t *testing.T) {
	t.Setenv("PENDING_OBSERVATION_COORDINATION", "")
	if cfg := Load(); !cfg.PendingObservationCoordination {
		t.Fatal("pending observation coordination should default to enabled")
	}
	t.Setenv("PENDING_OBSERVATION_COORDINATION", "false")
	if cfg := Load(); cfg.PendingObservationCoordination {
		t.Fatal("pending observation coordination should be disabled by feature flag")
	}
}

func TestFactLedgerPublicReadsDefaultsOnAndCanBeDisabled(t *testing.T) {
	t.Setenv("FACT_LEDGER_PUBLIC_READS", "")
	if cfg := Load(); !cfg.FactLedgerPublicReads {
		t.Fatal("fact ledger public reads should default to enabled")
	}
	t.Setenv("FACT_LEDGER_PUBLIC_READS", "false")
	if cfg := Load(); cfg.FactLedgerPublicReads {
		t.Fatal("fact ledger public reads should be disabled by rollback flag")
	}
}

func TestProductionRequiresCredentials(t *testing.T) {
	cfg := &Config{Environment: "production"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("production config without APP_TOKEN should fail")
	}
	cfg.AppToken = "secret"
	if err := cfg.Validate(); err == nil {
		t.Fatal("production config without MIMO_API_KEY should fail")
	}
	cfg.MiMoAPIKey = "mimo-key"
	cfg.SessionSigningKey = "production-session-signing-key-0123456789"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("production config with credentials should pass: %v", err)
	}
}

func TestLoadReadsSecondaryOperatorToken(t *testing.T) {
	t.Setenv("APP_TOKEN_SECONDARY", "secondary-secret")
	if got := Load().SecondaryAppToken; got != "secondary-secret" {
		t.Fatalf("SecondaryAppToken = %q, want configured secondary token", got)
	}
}

func TestAuthModeDefaultsAndProductionRequirement(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("AUTH_MODE", "")
	development := Load()
	if development.AuthMode != "dual" || development.SessionAuthRequired() {
		t.Fatalf("development auth defaults = mode %q required=%v", development.AuthMode, development.SessionAuthRequired())
	}

	production := &Config{Environment: "production", AuthMode: "dual"}
	if production.LegacyAuthAllowed() || !production.SessionAuthRequired() {
		t.Fatal("production session mode should reject legacy auth")
	}
	if err := production.Validate(); err == nil {
		t.Fatal("production without session signing key should fail")
	}
}

func TestOriginPolicy(t *testing.T) {
	development := &Config{Environment: "development"}
	if !development.OriginAllowed("http://localhost:7357") {
		t.Fatal("development should allow loopback web clients")
	}
	if development.OriginAllowed("https://example.com") {
		t.Fatal("development should not allow arbitrary remote origins")
	}

	production := &Config{
		Environment:    "production",
		AllowedOrigins: []string{"https://app.qiuqiu.example"},
	}
	if !production.OriginAllowed("https://app.qiuqiu.example") {
		t.Fatal("configured production origin should be allowed")
	}
	if production.OriginAllowed("https://attacker.example") {
		t.Fatal("unconfigured production origin should be rejected")
	}
	if !production.OriginAllowed("") {
		t.Fatal("native clients without an Origin header should be allowed")
	}
	if !production.OriginAllowedForHost("http://127.0.0.1:8080", "127.0.0.1:8080") {
		t.Fatal("production should allow pages served from the same origin")
	}
	if production.OriginAllowedForHost("https://attacker.example", "127.0.0.1:8080") {
		t.Fatal("same-origin allowance must not permit a different host")
	}
}

func TestLoadReadsAPISportsKey(t *testing.T) {
	t.Setenv("APISPORTS_API_KEY", "sports-key")
	if got := Load().APISportsAPIKey; got != "sports-key" {
		t.Fatalf("APISportsAPIKey = %q, want configured key", got)
	}
}

func TestLoadReadsAPISportsBaseURL(t *testing.T) {
	t.Setenv("APISPORTS_BASE_URL", "")
	if got := Load().APISportsBaseURL; got != "https://v3.football.api-sports.io" {
		t.Fatalf("default APISportsBaseURL = %q", got)
	}

	t.Setenv("APISPORTS_BASE_URL", "http://127.0.0.1:19090")
	if got := Load().APISportsBaseURL; got != "http://127.0.0.1:19090" {
		t.Fatalf("configured APISportsBaseURL = %q", got)
	}
}

func TestLoadReadsPrivacyRetentionDays(t *testing.T) {
	t.Setenv("PRIVACY_RETENTION_DAYS", "45")
	if got := Load().PrivacyRetentionDays; got != 45 {
		t.Fatalf("PrivacyRetentionDays = %d, want 45", got)
	}
	if err := (&Config{PrivacyRetentionDays: -1}).Validate(); err == nil {
		t.Fatal("negative privacy retention should fail validation")
	}
}

func TestLoadReadsModelGatewayAndContextBudgetSettings(t *testing.T) {
	t.Setenv("COMPANION_REALIZER_MODEL", "realizer-pro")
	t.Setenv("CONTEXT_TARGET_TOKENS", "1800")
	t.Setenv("CONTEXT_HARD_TOKENS", "3200")
	cfg := Load()
	if cfg.CompanionRealizerModel != "realizer-pro" || cfg.ContextTargetTokens != 1800 || cfg.ContextHardTokens != 3200 {
		t.Fatalf("gateway/context config = %+v", cfg)
	}
	t.Setenv("COMPANION_REALIZER_MODEL", "")
	t.Setenv("CONTEXT_TARGET_TOKENS", "")
	t.Setenv("CONTEXT_HARD_TOKENS", "")
	defaults := Load()
	if defaults.CompanionRealizerModel != "" || defaults.ContextTargetTokens != 0 || defaults.ContextHardTokens != 0 {
		t.Fatalf("gateway/context defaults = %+v", defaults)
	}
}

func TestMemoryRecallAndEmbeddingConfigDefaultsAndOverrides(t *testing.T) {
	for _, key := range []string{
		"EMBEDDING_BASE_URL", "EMBEDDING_API_KEY", "EMBEDDING_MODEL", "EMBEDDING_TIMEOUT_MS",
		"MEMORY_RECALL_ENABLED", "MEMORY_RECALL_TOP_K", "MEMORY_RECALL_MAX_PER_KIND",
		"MEMORY_RECALL_MIN_SCORE", "MEMORY_RECALL_RRF_K", "MEMORY_RECALL_VECTOR_WEIGHT",
		"MEMORY_RECALL_LEXICAL_WEIGHT", "MEMORY_RECALL_HALF_LIFE_DAYS", "MATCH_EPISODE_TTL_DAYS",
	} {
		t.Setenv(key, "")
	}
	defaults := Load()
	if defaults.EmbeddingConfigured() {
		t.Fatal("embedding must be disabled when key/model/base are empty")
	}
	if !defaults.MemoryRecallEnabled || defaults.MemoryRecallTopK != 3 || defaults.MemoryRecallMaxPerKind != 1 ||
		defaults.MemoryRecallMinScore != 0.15 || defaults.MemoryRecallRRFK != 60 ||
		defaults.MemoryRecallVectorWeight != 0.5 || defaults.MemoryRecallLexicalWeight != 0.5 ||
		defaults.MemoryRecallHalfLifeDays != 30 || defaults.MatchEpisodeTTLDays != 90 || defaults.EmbeddingTimeoutMS != 3000 {
		t.Fatalf("memory recall defaults = %+v", defaults)
	}
	if err := defaults.Validate(); err != nil {
		t.Fatalf("default config validate: %v", err)
	}

	t.Setenv("EMBEDDING_BASE_URL", "https://embed.example/v1")
	t.Setenv("EMBEDDING_API_KEY", "test-key")
	t.Setenv("EMBEDDING_MODEL", "embed-test")
	t.Setenv("EMBEDDING_TIMEOUT_MS", "1500")
	t.Setenv("MEMORY_RECALL_ENABLED", "false")
	t.Setenv("MEMORY_RECALL_TOP_K", "4")
	t.Setenv("MEMORY_RECALL_MAX_PER_KIND", "2")
	t.Setenv("MEMORY_RECALL_MIN_SCORE", "0.2")
	t.Setenv("MEMORY_RECALL_RRF_K", "20")
	t.Setenv("MEMORY_RECALL_VECTOR_WEIGHT", "0.7")
	t.Setenv("MEMORY_RECALL_LEXICAL_WEIGHT", "0.3")
	t.Setenv("MEMORY_RECALL_HALF_LIFE_DAYS", "14")
	t.Setenv("MATCH_EPISODE_TTL_DAYS", "45")
	configured := Load()
	if !configured.EmbeddingConfigured() || configured.EmbeddingTimeout() != 1500*time.Millisecond {
		t.Fatalf("configured embedding = %+v", configured)
	}
	if configured.MemoryRecallEnabled || configured.MemoryRecallTopK != 4 || configured.MemoryRecallMaxPerKind != 2 ||
		configured.MemoryRecallMinScore != 0.2 || configured.MemoryRecallRRFK != 20 ||
		configured.MemoryRecallVectorWeight != 0.7 || configured.MemoryRecallLexicalWeight != 0.3 ||
		configured.MemoryRecallHalfLifeDays != 14 || configured.MatchEpisodeTTLDays != 45 {
		t.Fatalf("configured recall = %+v", configured)
	}
}
