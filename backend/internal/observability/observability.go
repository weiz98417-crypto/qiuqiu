package observability

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// Redaction patterns mirror scripts/evals/redact.mjs so logs and eval
// artifacts never leak credentials or personal contact data.
var redactionPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)bearer\s+[a-z0-9._-]+`),
	regexp.MustCompile(`\b(?:(?:sk|pk|brz)[-_]|(?:ghp|gho|ghs)_)[A-Za-z0-9_-]{6,}\b`),
	regexp.MustCompile(`(?i)(api[_-]?key|token|secret|password)\s*[:=]\s*[^\s,;"]+`),
	regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`),
	regexp.MustCompile(`\b1[3-9]\d{9}\b`),
}

const redacted = "[REDACTED]"

func Redact(value string) string {
	result := value
	for _, pattern := range redactionPatterns {
		result = pattern.ReplaceAllString(result, redacted)
	}
	return result
}

func sensitiveKey(key string) bool {
	lower := strings.ToLower(key)
	for _, token := range []string{"authorization", "api_key", "apikey", "api-key", "secret", "password", "token"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func redactAttr(_ []string, attr slog.Attr) slog.Attr {
	if sensitiveKey(attr.Key) {
		if attr.Value.Kind() == slog.KindString && attr.Value.String() == "" {
			return attr
		}
		return slog.String(attr.Key, redacted)
	}
	if attr.Value.Kind() == slog.KindString {
		return slog.String(attr.Key, Redact(attr.Value.String()))
	}
	if attr.Value.Kind() == slog.KindAny {
		if err, ok := attr.Value.Any().(error); ok && err != nil {
			return slog.String(attr.Key, Redact(err.Error()))
		}
	}
	return attr
}

func parseLevel(level string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// NewLogger builds a structured slog logger with redaction enabled.
func NewLogger(writer io.Writer, format, level, service string) *slog.Logger {
	if writer == nil {
		writer = io.Discard
	}
	options := &slog.HandlerOptions{
		Level:       parseLevel(level),
		ReplaceAttr: redactAttr,
	}
	var handler slog.Handler
	if strings.EqualFold(strings.TrimSpace(format), "text") {
		handler = slog.NewTextHandler(writer, options)
	} else {
		handler = slog.NewJSONHandler(writer, options)
	}
	logger := slog.New(handler)
	if service != "" {
		logger = logger.With("service", service)
	}
	return logger
}

var (
	loggerMu     sync.RWMutex
	defaultLog   = NewLogger(os.Stderr, "json", os.Getenv("LOG_LEVEL"), "qiuqiu")
	defaultTrace = NewTracer(TracerConfig{Service: "qiuqiu"})
)

// Init configures the process-wide logger and tracer from environment.
func Init(service string) {
	if strings.TrimSpace(service) == "" {
		service = "qiuqiu"
	}
	format := envOr("LOG_FORMAT", "json")
	level := envOr("LOG_LEVEL", "info")
	loggerMu.Lock()
	defaultLog = NewLogger(os.Stderr, format, level, service)
	defaultTrace = NewTracer(TracerConfig{
		Service:  service,
		Exporter: os.Getenv("QIUQIU_TRACE_EXPORTER"),
		File:     os.Getenv("QIUQIU_TRACE_FILE"),
	})
	loggerMu.Unlock()
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func Logger() *slog.Logger {
	loggerMu.RLock()
	defer loggerMu.RUnlock()
	return defaultLog
}

// WithCorrelation attaches business correlation identifiers to a logger.
func WithCorrelation(logger *slog.Logger, traceID, matchID, userID, connectionID string) *slog.Logger {
	if logger == nil {
		logger = Logger()
	}
	attrs := make([]any, 0, 8)
	if traceID != "" {
		attrs = append(attrs, "traceId", traceID)
	}
	if matchID != "" {
		attrs = append(attrs, "matchId", matchID)
	}
	if userID != "" {
		attrs = append(attrs, "userId", userID)
	}
	if connectionID != "" {
		attrs = append(attrs, "connectionId", connectionID)
	}
	if len(attrs) == 0 {
		return logger
	}
	return logger.With(attrs...)
}

func Infof(format string, args ...any) {
	Logger().Info(Redact(fmt.Sprintf(format, args...)))
}

func Warnf(format string, args ...any) {
	Logger().Warn(Redact(fmt.Sprintf(format, args...)))
}

func Errorf(format string, args ...any) {
	Logger().Error(Redact(fmt.Sprintf(format, args...)))
}

func Printf(format string, args ...any) {
	Infof(format, args...)
}

func Println(args ...any) {
	Logger().Info(Redact(strings.TrimSpace(fmt.Sprintln(args...))))
}

func Fatalf(format string, args ...any) {
	Logger().Error(Redact(fmt.Sprintf(format, args...)))
	os.Exit(1)
}

func Fatal(args ...any) {
	Logger().Error(Redact(strings.TrimSpace(fmt.Sprintln(args...))))
	os.Exit(1)
}

func Info(message string, attrs ...any) {
	Logger().Info(Redact(message), sanitizeAttrs(attrs)...)
}

func Warn(message string, attrs ...any) {
	Logger().Warn(Redact(message), sanitizeAttrs(attrs)...)
}

func Error(message string, attrs ...any) {
	Logger().Error(Redact(message), sanitizeAttrs(attrs)...)
}

func sanitizeAttrs(attrs []any) []any {
	out := make([]any, 0, len(attrs))
	for index := 0; index+1 < len(attrs); index += 2 {
		key, ok := attrs[index].(string)
		if !ok {
			continue
		}
		value := attrs[index+1]
		if sensitiveKey(key) {
			out = append(out, key, redacted)
			continue
		}
		if text, ok := value.(string); ok {
			value = Redact(text)
		} else if err, ok := value.(error); ok && err != nil {
			value = Redact(err.Error())
		}
		out = append(out, key, value)
	}
	return out
}

// SpanRecord is a lightweight, dependency-free span record that can be
// exported as JSONL when QIUQIU_TRACE_EXPORTER is enabled.
type SpanRecord struct {
	Name         string         `json:"name"`
	Service      string         `json:"service,omitempty"`
	TraceID      string         `json:"traceId"`
	SpanID       string         `json:"spanId"`
	ParentSpanID string         `json:"parentSpanId,omitempty"`
	Attributes   map[string]any `json:"attributes,omitempty"`
	StartedAt    time.Time      `json:"startedAt"`
	EndedAt      time.Time      `json:"endedAt"`
	DurationMS   int64          `json:"durationMs"`
	Status       string         `json:"status"`
	Error        string         `json:"error,omitempty"`
}

type TracerConfig struct {
	Service      string
	Exporter     string // "", "none", "memory", "stdout", "jsonl", "otlp"
	File         string
	OTLPEndpoint string
	// OTelExporter optionally injects an OpenTelemetry SpanExporter (used by tests).
	OTelExporter sdktrace.SpanExporter
}

type Tracer struct {
	service string

	mu       sync.Mutex
	records  []SpanRecord
	max      int
	writer   io.WriteCloser
	provider *sdktrace.TracerProvider
	otel     trace.Tracer
}

func NewTracer(cfg TracerConfig) *Tracer {
	tracer := &Tracer{service: cfg.Service, max: 500}
	exporter := strings.ToLower(strings.TrimSpace(cfg.Exporter))
	if exporter == "" && (strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")) != "" || strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")) != "") {
		exporter = "otlp"
	}
	var spanExporters []sdktrace.SpanExporter
	var batchExporters []sdktrace.SpanExporter
	switch exporter {
	case "stdout":
		tracer.writer = nopWriteCloser{os.Stdout}
	case "jsonl", "file":
		path := strings.TrimSpace(cfg.File)
		if path != "" {
			if file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
				tracer.writer = file
			}
		}
	case "otlp":
		options := []otlptracehttp.Option{}
		if endpoint := strings.TrimSpace(cfg.OTLPEndpoint); endpoint != "" {
			options = append(options, otlptracehttp.WithEndpointURL(endpoint))
		}
		if otlpExporter, err := otlptracehttp.New(context.Background(), options...); err == nil {
			batchExporters = append(batchExporters, otlpExporter)
		}
	}
	if cfg.OTelExporter != nil {
		spanExporters = append(spanExporters, cfg.OTelExporter)
	}
	if len(spanExporters) > 0 || len(batchExporters) > 0 {
		providerOptions := []sdktrace.TracerProviderOption{
			sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", cfg.Service))),
		}
		for _, exporter := range spanExporters {
			providerOptions = append(providerOptions, sdktrace.WithSyncer(exporter))
		}
		for _, exporter := range batchExporters {
			providerOptions = append(providerOptions, sdktrace.WithBatcher(exporter))
		}
		provider := sdktrace.NewTracerProvider(providerOptions...)
		tracer.provider = provider
		tracer.otel = provider.Tracer("qiuqiu")
	}
	return tracer
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

var (
	tracerMu        sync.RWMutex
	defaultTracerFn = func() *Tracer { return defaultTrace }
)

func CurrentTracer() *Tracer {
	tracerMu.RLock()
	defer tracerMu.RUnlock()
	return defaultTracerFn()
}

func SetTracerForTest(tracer *Tracer) func() {
	tracerMu.Lock()
	previous := defaultTracerFn
	if tracer == nil {
		defaultTracerFn = func() *Tracer { return nil }
	} else {
		defaultTracerFn = func() *Tracer { return tracer }
	}
	tracerMu.Unlock()
	return func() {
		tracerMu.Lock()
		defaultTracerFn = previous
		tracerMu.Unlock()
	}
}

func (tracer *Tracer) Records() []SpanRecord {
	if tracer == nil {
		return nil
	}
	tracer.mu.Lock()
	defer tracer.mu.Unlock()
	return append([]SpanRecord(nil), tracer.records...)
}

func (tracer *Tracer) export(record SpanRecord) {
	if tracer == nil {
		return
	}
	tracer.mu.Lock()
	tracer.records = append(tracer.records, record)
	if len(tracer.records) > tracer.max {
		tracer.records = tracer.records[len(tracer.records)-tracer.max:]
	}
	writer := tracer.writer
	tracer.mu.Unlock()
	if writer != nil {
		encoded, err := json.Marshal(record)
		if err != nil {
			return
		}
		_, _ = writer.Write(append(encoded, '\n'))
	}
}

func (tracer *Tracer) Shutdown(ctx context.Context) error {
	if tracer == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tracer.mu.Lock()
	provider := tracer.provider
	writer := tracer.writer
	tracer.writer = nil
	tracer.mu.Unlock()
	if provider != nil {
		// Best-effort flush: a missing collector must not break graceful shutdown.
		_ = provider.Shutdown(ctx)
	}
	if writer != nil {
		return writer.Close()
	}
	return nil
}

// Shutdown flushes the process-wide tracer (files/stdout are unbuffered but
// this closes the file descriptor cleanly).
func Shutdown(ctx context.Context) error {
	tracer := CurrentTracer()
	if tracer == nil {
		return nil
	}
	return tracer.Shutdown(ctx)
}

type spanContextKey struct{}

type spanContext struct {
	traceID string
	spanID  string
}

type Span struct {
	tracer   *Tracer
	record   SpanRecord
	otelSpan trace.Span
	ended    bool
	mu       sync.Mutex
}

func randomID() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("%016x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buffer)
}

func randomSpanID() string {
	buffer := make([]byte, 8)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("%016x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buffer)
}

func StartSpan(ctx context.Context, name string, attrs ...any) (context.Context, *Span) {
	tracer := CurrentTracer()
	if ctx == nil {
		ctx = context.Background()
	}
	if tracer == nil {
		return ctx, &Span{}
	}
	parent, _ := ctx.Value(spanContextKey{}).(spanContext)
	traceID := parent.traceID
	if traceID == "" {
		traceID = randomID()
	}
	spanID := randomSpanID()
	record := SpanRecord{
		Name: name, Service: tracer.service, TraceID: traceID, SpanID: spanID,
		ParentSpanID: parent.spanID, Attributes: map[string]any{}, StartedAt: time.Now().UTC(),
	}
	for index := 0; index+1 < len(attrs); index += 2 {
		key, ok := attrs[index].(string)
		if !ok {
			continue
		}
		if key == "traceId" {
			if value, ok := attrs[index+1].(string); ok && value != "" {
				record.TraceID = value
			}
			continue
		}
		record.Attributes[key] = sanitizeValue(attrs[index+1])
	}
	span := &Span{tracer: tracer, record: record}
	if tracer.otel != nil {
		otelAttrs := make([]attribute.KeyValue, 0, len(record.Attributes)+1)
		for key, value := range record.Attributes {
			otelAttrs = append(otelAttrs, otelAttribute(key, value))
		}
		otelAttrs = append(otelAttrs, attribute.String("qiuqiu.business_trace_id", record.TraceID))
		otelCtx, otelSpan := tracer.otel.Start(ctx, name, trace.WithAttributes(otelAttrs...))
		span.otelSpan = otelSpan
		ctx = context.WithValue(otelCtx, spanContextKey{}, spanContext{traceID: record.TraceID, spanID: spanID})
		return ctx, span
	}
	ctx = context.WithValue(ctx, spanContextKey{}, spanContext{traceID: record.TraceID, spanID: spanID})
	return ctx, span
}

func otelAttribute(key string, value any) attribute.KeyValue {
	switch typed := value.(type) {
	case string:
		return attribute.String(key, typed)
	case bool:
		return attribute.Bool(key, typed)
	case int:
		return attribute.Int(key, typed)
	case int64:
		return attribute.Int64(key, typed)
	case float64:
		return attribute.Float64(key, typed)
	default:
		return attribute.String(key, fmt.Sprint(typed))
	}
}

func sanitizeValue(value any) any {
	switch typed := value.(type) {
	case string:
		return Redact(typed)
	case error:
		if typed == nil {
			return nil
		}
		return Redact(typed.Error())
	default:
		return value
	}
}

func (span *Span) SetAttribute(key string, value any) {
	if span == nil || span.tracer == nil {
		return
	}
	span.mu.Lock()
	defer span.mu.Unlock()
	if span.record.Attributes == nil {
		span.record.Attributes = map[string]any{}
	}
	sanitized := sanitizeValue(value)
	span.record.Attributes[key] = sanitized
	if span.otelSpan != nil {
		span.otelSpan.SetAttributes(otelAttribute(key, sanitized))
	}
}

func (span *Span) End(err error) {
	if span == nil {
		return
	}
	span.mu.Lock()
	if span.ended {
		span.mu.Unlock()
		return
	}
	span.ended = true
	span.record.EndedAt = time.Now().UTC()
	span.record.DurationMS = span.record.EndedAt.Sub(span.record.StartedAt).Milliseconds()
	if err != nil {
		span.record.Status = "error"
		span.record.Error = Redact(err.Error())
	} else {
		span.record.Status = "ok"
	}
	otelSpan := span.otelSpan
	record := span.record
	span.mu.Unlock()
	if otelSpan != nil {
		if err != nil {
			otelSpan.RecordError(err)
			otelSpan.SetStatus(codes.Error, Redact(err.Error()))
		} else {
			otelSpan.SetStatus(codes.Ok, "")
		}
		otelSpan.End()
	}
	span.tracer.export(record)
}

func (span *Span) Record() SpanRecord {
	if span == nil {
		return SpanRecord{}
	}
	span.mu.Lock()
	defer span.mu.Unlock()
	return span.record
}
