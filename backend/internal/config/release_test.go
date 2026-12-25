package config

import (
	"strings"
	"testing"
)

func productionReleaseConfig() *Config {
	return &Config{
		Environment:         "production",
		AuthMode:            "session",
		AppToken:            "release-token",
		MiMoAPIKey:          "release-key",
		SessionSigningKey:   strings.Repeat("s", 32),
		JWTSecret:           strings.Repeat("j", 32),
		DatabaseURL:         "postgres://qiuqiu:password@postgres:5432/qiuqiu",
		AllowedOrigins:      []string{"https://qiuqiu.example"},
		KnowledgeDir:        "knowledge",
		DeletionRegistryDir: "deletion-registry",
	}
}

func TestProductionReleaseRejectsMissingPersistenceAndLoginConfiguration(t *testing.T) {
	for _, scenario := range []struct {
		name      string
		configure func(*Config)
		want      string
	}{
		{"database", func(cfg *Config) { cfg.DatabaseURL = "" }, "DATABASE_URL"},
		{"database scheme", func(cfg *Config) { cfg.DatabaseURL = "https://postgres" }, "DATABASE_URL"},
		{"operator login", func(cfg *Config) { cfg.JWTSecret = "" }, "QIUQIU_JWT_SECRET"},
		{"short operator secret", func(cfg *Config) { cfg.JWTSecret = "short" }, "QIUQIU_JWT_SECRET"},
		{"knowledge", func(cfg *Config) { cfg.KnowledgeDir = "" }, "KNOWLEDGE_DIR"},
		{"deletion registry", func(cfg *Config) { cfg.DeletionRegistryDir = "" }, "QIUQIU_DELETION_REGISTRY_DIR"},
		{"origins", func(cfg *Config) { cfg.AllowedOrigins = nil }, "ALLOWED_ORIGINS"},
		{"origin path", func(cfg *Config) { cfg.AllowedOrigins = []string{"https://qiuqiu.example/path"} }, "ALLOWED_ORIGINS"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			cfg := productionReleaseConfig()
			scenario.configure(cfg)
			if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), scenario.want) {
				t.Fatalf("Validate() = %v, want %s rejection", err, scenario.want)
			}
		})
	}
}

func TestProductionReleaseAcceptsConfiguredPersistentBaseline(t *testing.T) {
	if err := productionReleaseConfig().Validate(); err != nil {
		t.Fatalf("valid production baseline: %v", err)
	}
}

func TestExplicitEmptyMemobaseURLDisablesTheOptionalAdapter(t *testing.T) {
	t.Setenv("MEMOBASE_URL", "")
	if url := Load().MemobaseURL; url != "" {
		t.Fatalf("explicitly disabled Memobase URL=%q", url)
	}
}
