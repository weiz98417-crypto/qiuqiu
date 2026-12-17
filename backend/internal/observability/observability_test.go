package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewLoggerWritesRedactedJSONFields(t *testing.T) {
	var buffer bytes.Buffer
	logger := NewLogger(&buffer, "json", "info", "qiuqiu-server")
	logger.Info("request failed api_key=sk-secret12345", "userId", "user-1", "authorization", "Bearer abc123", "contact", "a@b.com", "phone", "13800138000", "error", errors.New("bad token=brz_abcdef12"))
	line := strings.TrimSpace(buffer.String())
	var decoded map[string]interface{}
	if err := json.Unmarshal([]byte(line), &decoded); err != nil {
		t.Fatalf("decode log line: %v line=%q", err, line)
	}
	if decoded["level"] != "INFO" || decoded["service"] != "qiuqiu-server" || decoded["userId"] != "user-1" {
		t.Fatalf("structured fields missing: %v", decoded)
	}
	for _, raw := range []string{line} {
		for _, secret := range []string{"sk-secret12345", "Bearer abc123", "a@b.com", "13800138000", "brz_abcdef12"} {
			if strings.Contains(raw, secret) {
				t.Fatalf("log leaked %q: %s", secret, raw)
			}
		}
	}
	if decoded["authorization"] != "[REDACTED]" {
		t.Fatalf("sensitive key not redacted: %v", decoded)
	}
	if !strings.Contains(line, "[REDACTED]") {
		t.Fatalf("expected redaction marker: %s", line)
	}
}

func TestNewLoggerHonorsLevelAndTextFormat(t *testing.T) {
	var buffer bytes.Buffer
	logger := NewLogger(&buffer, "text", "warn", "")
	logger.Info("hidden")
	logger.Warn("shown", "traceId", "trace-1")
	if strings.Contains(buffer.String(), "hidden") || !strings.Contains(buffer.String(), "shown") || !strings.Contains(buffer.String(), "traceId=trace-1") {
		t.Fatalf("unexpected log output: %q", buffer.String())
	}
}

func TestTracerRecordsParentChildSpansAndExportsJSONL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spans.jsonl")
	tracer := NewTracer(TracerConfig{Service: "test-service", Exporter: "jsonl", File: path})
	restore := SetTracerForTest(tracer)
	defer restore()

	ctx, parent := StartSpan(context.Background(), "ws.connection", "matchId", "match-1")
	ctx, child := StartSpan(ctx, "turn.handle", "traceId", "trace-business-1", "userId", "user-1")
	child.SetAttribute("reason", "ok")
	child.End(nil)
	parent.End(errors.New("closed token=secret123"))

	records := tracer.Records()
	if len(records) != 2 {
		t.Fatalf("records = %+v", records)
	}
	childRecord := records[0]
	if childRecord.Name != "turn.handle" || childRecord.TraceID != "trace-business-1" || childRecord.ParentSpanID != parent.Record().SpanID || childRecord.Status != "ok" || childRecord.DurationMS < 0 || childRecord.Attributes["userId"] != "user-1" {
		t.Fatalf("child record = %+v", childRecord)
	}
	parentRecord := records[1]
	if parentRecord.Name != "ws.connection" || parentRecord.Status != "error" || !strings.Contains(parentRecord.Error, "[REDACTED]") || strings.Contains(parentRecord.Error, "secret123") {
		t.Fatalf("parent record = %+v", parentRecord)
	}
	if parentRecord.TraceID == "" || parentRecord.TraceID == childRecord.TraceID {
		// Child overrides traceId explicitly for business correlation.
		if parentRecord.TraceID == "" {
			t.Fatalf("parent trace id missing: %+v", parentRecord)
		}
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read span file: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	if len(lines) != 2 {
		t.Fatalf("span file lines = %d body=%q", len(lines), string(body))
	}
	var decoded SpanRecord
	if err := json.Unmarshal([]byte(lines[0]), &decoded); err != nil || decoded.Name != "turn.handle" {
		t.Fatalf("decoded span = %+v err=%v", decoded, err)
	}
	if strings.Contains(string(body), "secret123") {
		t.Fatalf("span export leaked token: %s", string(body))
	}
	if err := tracer.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
}

func TestNoTracerSpansAreSafe(t *testing.T) {
	restore := SetTracerForTest(nil)
	defer restore()
	ctx, span := StartSpan(context.Background(), "noop", "key", "value")
	if ctx == nil {
		t.Fatal("nil context returned")
	}
	span.SetAttribute("a", "b")
	span.End(nil)
	if len(span.Record().Attributes) != 0 {
		t.Fatalf("noop span should not record: %+v", span.Record())
	}
}

func TestRedactKeepsOrdinaryData(t *testing.T) {
	if got := Redact("trace_58a286c5 match-1 2-1"); got != "trace_58a286c5 match-1 2-1" {
		t.Fatalf("ordinary data changed: %q", got)
	}
}

func TestTracerOTLPExporterPostsSpansAndToleratesCollectorFailure(t *testing.T) {
	payloads := make(chan string, 2)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/traces" {
			t.Errorf("otlp path = %q", r.URL.Path)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("otlp content type = %q", r.Header.Get("Content-Type"))
		}
		var decoded map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&decoded); err != nil {
			t.Errorf("decode otlp payload: %v", err)
		}
		encoded, _ := json.Marshal(decoded)
		payloads <- string(encoded)
		w.WriteHeader(http.StatusOK)
	}))
	defer collector.Close()

	tracer := NewTracer(TracerConfig{Service: "svc", Exporter: "otlp", OTLPEndpoint: collector.URL + "/v1/traces"})
	restore := SetTracerForTest(tracer)
	defer restore()
	_, span := StartSpan(context.Background(), "turn.handle", "traceId", "trace-otlp-1", "userId", "user-1")
	span.SetAttribute("reason", "ok")
	span.End(nil)
	if err := tracer.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	select {
	case payload := <-payloads:
		if !strings.Contains(payload, "turn.handle") || !strings.Contains(payload, "trace-otlp-1") || !strings.Contains(payload, "qiuqiu-server") && !strings.Contains(payload, "svc") {
			t.Fatalf("otlp payload = %s", payload)
		}
	case <-time.After(time.Second):
		t.Fatal("collector did not receive OTLP payload")
	}

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	envTracer := NewTracer(TracerConfig{Service: "env-svc"})
	restoreEnv := SetTracerForTest(envTracer)
	defer restoreEnv()
	_, envSpan := StartSpan(context.Background(), "env.span", "traceId", "trace-env-1")
	envSpan.End(nil)
	if err := envTracer.Shutdown(context.Background()); err != nil {
		t.Fatalf("env tracer shutdown: %v", err)
	}
	select {
	case payload := <-payloads:
		if !strings.Contains(payload, "env.span") {
			t.Fatalf("env otlp payload = %s", payload)
		}
	case <-time.After(time.Second):
		t.Fatal("env OTLP endpoint did not receive payload")
	}
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")

	unreachable := NewTracer(TracerConfig{Service: "svc", Exporter: "otlp", OTLPEndpoint: "http://127.0.0.1:1/v1/traces"})
	restoreUnreachable := SetTracerForTest(unreachable)
	defer restoreUnreachable()
	_, span = StartSpan(context.Background(), "noop", "traceId", "trace-otlp-2")
	span.End(nil)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := unreachable.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("unreachable collector should not fail shutdown: %v", err)
	}
}
