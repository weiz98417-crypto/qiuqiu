package runtimehealth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProbeSeparatesLivenessReadinessAndOptionalDegradation(t *testing.T) {
	probe := New(map[string]Check{"database": func(_ context.Context) error { return nil }}, map[string]Check{"tts": func(_ context.Context) error { return errors.New("offline") }})
	live := httptest.NewRecorder()
	probe.Live(live, httptest.NewRequest(http.MethodGet, "/health", nil))
	if live.Code != http.StatusOK || !strings.Contains(live.Body.String(), "alive") {
		t.Fatalf("liveness = %d %s", live.Code, live.Body.String())
	}
	ready := httptest.NewRecorder()
	probe.Ready(ready, httptest.NewRequest(http.MethodGet, "/ready", nil))
	if ready.Code != http.StatusOK || !strings.Contains(ready.Body.String(), "degraded") {
		t.Fatalf("readiness = %d %s", ready.Code, ready.Body.String())
	}
	probe.Drain()
	ready = httptest.NewRecorder()
	probe.Ready(ready, httptest.NewRequest(http.MethodGet, "/ready", nil))
	if ready.Code != http.StatusServiceUnavailable || !strings.Contains(ready.Body.String(), "draining") {
		t.Fatalf("draining readiness = %d %s", ready.Code, ready.Body.String())
	}
}
