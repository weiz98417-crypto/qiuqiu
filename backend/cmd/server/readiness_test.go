package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"qiuqiu/internal/config"
)

type failingPinger struct{ err error }

func (p failingPinger) Ping(context.Context) error { return p.err }

func TestReadinessMemoryModeWithoutProvidersIsDegraded(t *testing.T) {
	cfg := &config.Config{Environment: "development"}
	handler := handleReadiness(cfg, nil, nil, nil, nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/ready", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	var payload readinessResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Status != "degraded" {
		t.Fatalf("status = %q, want degraded", payload.Status)
	}
	if payload.Components["postgres"].Status != "skipped" {
		t.Fatalf("postgres component = %+v", payload.Components["postgres"])
	}
	if payload.Components["tts"].Status != "degraded" {
		t.Fatalf("tts component = %+v", payload.Components["tts"])
	}
}

func TestReadinessReportsUnavailableWhenPostgresPingFails(t *testing.T) {
	cfg := &config.Config{Environment: "production", MiMoAPIKey: "mimo", MiMoBaseURL: "https://example", BreezeAPIKey: "breeze"}
	handler := handleReadiness(cfg, failingPinger{err: errors.New("down")}, nil, nil, nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/ready", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", recorder.Code)
	}
	var payload readinessResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Status != "unavailable" || payload.Components["postgres"].Status != "unavailable" {
		t.Fatalf("payload = %+v", payload)
	}
	if payload.Components["llm"].Status != "ok" || payload.Components["asr"].Status != "ok" || payload.Components["tts"].Status != "ok" {
		t.Fatalf("provider components = %+v", payload.Components)
	}
}

func TestReadinessRejectsNonGet(t *testing.T) {
	handler := handleReadiness(&config.Config{}, nil, nil, nil, nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/ready", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", recorder.Code)
	}
}
