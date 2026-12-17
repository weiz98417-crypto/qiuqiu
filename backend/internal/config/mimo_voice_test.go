package config

import "testing"

func TestBreezeTTSConfigDefaults(t *testing.T) {
	t.Setenv("BREEZE_API_KEY", "")
	t.Setenv("BREEZE_BASE_URL", "")
	t.Setenv("BREEZE_TTS_MODEL", "")
	t.Setenv("BREEZE_TTS_LANGUAGE", "")
	t.Setenv("BREEZE_TTS_VOICE", "")
	t.Setenv("BREEZE_MAX_CONCURRENCY", "")
	cfg := Load()
	if cfg.BreezeAPIKey != "" {
		t.Fatalf("default BreezeAPIKey = %q", cfg.BreezeAPIKey)
	}
	if cfg.BreezeBaseURL != "https://api.breeze.blue" {
		t.Fatalf("default BreezeBaseURL = %q", cfg.BreezeBaseURL)
	}
	if cfg.BreezeTTSModel != "breeze-tts-2" || cfg.BreezeTTSLanguage != "zh" || cfg.BreezeTTSVoice != "voc_d7fhsuhdaptx" {
		t.Fatalf("unexpected Breeze TTS defaults: %+v", cfg)
	}
	if cfg.BreezeMaxConcurrency != 2 {
		t.Fatalf("default BreezeMaxConcurrency = %d, want 2", cfg.BreezeMaxConcurrency)
	}
}
