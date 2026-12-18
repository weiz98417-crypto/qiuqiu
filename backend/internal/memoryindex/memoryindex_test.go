package memoryindex

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTokenizeBuildsCJKBigramsAndLatinWords(t *testing.T) {
	tokens := Tokenize("高位压迫 gegen Pressing 2-1！")
	want := []string{"1", "2", "gegen", "pressing", "位压", "压迫", "高位"}
	if !reflect.DeepEqual(tokens, want) {
		t.Fatalf("tokens = %v, want %v", tokens, want)
	}
	if single := Tokenize("好"); !reflect.DeepEqual(single, []string{"好"}) {
		t.Fatalf("single CJK token = %v", single)
	}
	if empty := Tokenize("  ，。 "); len(empty) != 0 {
		t.Fatalf("punctuation-only tokens = %v", empty)
	}
}

func TestLexicalScoreUsesCoverageAndJaccard(t *testing.T) {
	query := Tokenize("这场的高位压迫怎么看")
	document := Tokenize("高位压迫")
	score := LexicalScore(query, document)
	if score <= 0 || score >= 1 {
		t.Fatalf("partial overlap score = %v, want 0..1 exclusive", score)
	}
	if full := LexicalScore(Tokenize("高位压迫"), Tokenize("高位压迫")); full != 1 {
		t.Fatalf("full overlap score = %v, want 1", full)
	}
	if empty := LexicalScore(nil, document); empty != 0 {
		t.Fatalf("empty query score = %v, want 0", empty)
	}
}

func TestCosineNormalizesAndRejectsMismatchedVectors(t *testing.T) {
	score, ok := Cosine([]float32{1, 0}, []float32{1, 0})
	if !ok || score != 1 {
		t.Fatalf("identical cosine = %v ok=%v", score, ok)
	}
	orthogonal, ok := Cosine([]float32{1, 0}, []float32{0, 1})
	if !ok || orthogonal != 0 {
		t.Fatalf("orthogonal cosine = %v ok=%v", orthogonal, ok)
	}
	if _, ok := Cosine([]float32{1}, []float32{1, 2}); ok {
		t.Fatal("mismatched dimensions must be rejected")
	}
	if _, ok := Cosine(nil, []float32{1}); ok {
		t.Fatal("empty vectors must be rejected")
	}
}

type fakeEmbedder struct {
	mu      sync.Mutex
	model   string
	enabled bool
	calls   int
	inputs  [][]string
	fail    error
}

func (embedder *fakeEmbedder) Configured() bool { return embedder != nil && embedder.enabled }

func (embedder *fakeEmbedder) Model() string {
	if embedder == nil {
		return ""
	}
	return embedder.model
}

func (embedder *fakeEmbedder) EmbedBatch(_ context.Context, inputs []string) ([]EmbedResult, error) {
	embedder.mu.Lock()
	defer embedder.mu.Unlock()
	embedder.calls++
	embedder.inputs = append(embedder.inputs, append([]string(nil), inputs...))
	if embedder.fail != nil {
		return nil, embedder.fail
	}
	results := make([]EmbedResult, len(inputs))
	for index, input := range inputs {
		// Deterministic 3-d vector derived from token count so tests can assert
		// similarity ordering without calling a real provider.
		tokens := len(Tokenize(input))
		results[index] = EmbedResult{
			Vector:     []float32{float32(tokens), 1, float32(len([]rune(input)) % 7)},
			Model:      embedder.model,
			Dimensions: 3,
		}
	}
	return results, nil
}

func (embedder *fakeEmbedder) callCount() int {
	embedder.mu.Lock()
	defer embedder.mu.Unlock()
	return embedder.calls
}

func testDocs() []Doc {
	return []Doc{
		{MemoryID: "m1", MatchID: "match-1", Kind: "taste_evidence", Text: "偏好高位压迫"},
		{MemoryID: "m2", MatchID: "match-1", Kind: "open_thread", Text: "中场出球问题"},
	}
}

func TestSyncUserIndexesEmbedsCachesAndCleansStaleRows(t *testing.T) {
	store := NewMemoryStore()
	embedder := &fakeEmbedder{model: "embed-v1", enabled: true}
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	service := NewService(store, embedder).WithNow(func() time.Time { return now })

	result := service.SyncUser(context.Background(), "user-1", testDocs())
	if result.Indexed != 2 || result.Degraded != 0 || len(result.Errors) != 0 {
		t.Fatalf("first sync result = %+v", result)
	}
	if embedder.callCount() != 1 {
		t.Fatalf("embed calls = %d, want 1 batched call", embedder.callCount())
	}
	entries, err := service.Lookup(context.Background(), "user-1")
	if err != nil || len(entries) != 2 {
		t.Fatalf("lookup entries=%v err=%v", entries, err)
	}
	first, ok := entries["m1"]
	if !ok || first.ContentHash == "" || len(first.SearchTokens) == 0 || len(first.Embedding) != 3 || first.EmbeddingModel != "embed-v1" || first.EmbeddingDimensions != 3 {
		t.Fatalf("m1 entry = %+v", first)
	}
	if !reflect.DeepEqual(first.SearchTokens, Tokenize("偏好高位压迫")) {
		t.Fatalf("tokens = %v", first.SearchTokens)
	}

	// Content-hash cache: identical resync performs no provider call and no write.
	now = now.Add(time.Hour)
	second := service.SyncUser(context.Background(), "user-1", testDocs())
	if second.Indexed != 0 || second.Skipped != 2 || embedder.callCount() != 1 {
		t.Fatalf("second sync result=%+v calls=%d", second, embedder.callCount())
	}
	again, _ := service.Lookup(context.Background(), "user-1")
	if !again["m1"].IndexedAt.Equal(first.IndexedAt) {
		t.Fatalf("unchanged entry timestamp moved: %v -> %v", first.IndexedAt, again["m1"].IndexedAt)
	}

	// Changed content re-embeds; removed docs delete their rows.
	changed := []Doc{
		{MemoryID: "m1", MatchID: "match-1", Kind: "taste_evidence", Text: "偏好边路传中"},
		{MemoryID: "m3", MatchID: "match-2", Kind: "match_episode", Text: "西班牙 2-1 德国"},
	}
	third := service.SyncUser(context.Background(), "user-1", changed)
	if third.Indexed != 2 || third.Deleted != 1 || third.Degraded != 0 {
		t.Fatalf("third sync result = %+v", third)
	}
	if embedder.callCount() != 2 {
		t.Fatalf("embed calls after change = %d, want 2", embedder.callCount())
	}
	entries, _ = service.Lookup(context.Background(), "user-1")
	if len(entries) != 2 {
		t.Fatalf("entries after stale cleanup = %+v", entries)
	}
	if _, exists := entries["m2"]; exists {
		t.Fatalf("stale entry m2 still present: %+v", entries)
	}

	// Model switch recomputes embeddings even when content hash is unchanged.
	embedder.mu.Lock()
	embedder.model = "embed-v2"
	embedder.mu.Unlock()
	fourth := service.SyncUser(context.Background(), "user-1", changed)
	if fourth.Indexed != 2 || fourth.Degraded != 0 || embedder.callCount() != 3 {
		t.Fatalf("model switch result=%+v calls=%d", fourth, embedder.callCount())
	}
	entries, _ = service.Lookup(context.Background(), "user-1")
	if entries["m1"].EmbeddingModel != "embed-v2" {
		t.Fatalf("entry model after switch = %q", entries["m1"].EmbeddingModel)
	}
}

func TestSyncUserDegradesWithoutBlockingLexicalIndex(t *testing.T) {
	t.Run("not configured", func(t *testing.T) {
		store := NewMemoryStore()
		embedder := &fakeEmbedder{model: "embed-v1", enabled: false}
		service := NewService(store, embedder)
		result := service.SyncUser(context.Background(), "user-1", testDocs())
		if result.Indexed != 2 || result.Degraded != 2 || embedder.callCount() != 0 {
			t.Fatalf("result=%+v calls=%d", result, embedder.callCount())
		}
		if len(result.Reasons) != 1 || result.Reasons[0] != DegradedReasonEmbeddingNotConfigured {
			t.Fatalf("reasons = %v", result.Reasons)
		}
		entries, _ := service.Lookup(context.Background(), "user-1")
		if len(entries) != 2 || len(entries["m1"].SearchTokens) == 0 || len(entries["m1"].Embedding) != 0 {
			t.Fatalf("entries = %+v", entries)
		}
	})
	t.Run("provider failure", func(t *testing.T) {
		store := NewMemoryStore()
		embedder := &fakeEmbedder{model: "embed-v1", enabled: true, fail: errors.New("embedding status 429")}
		service := NewService(store, embedder)
		result := service.SyncUser(context.Background(), "user-1", testDocs())
		if result.Indexed != 2 || result.Degraded != 2 {
			t.Fatalf("result = %+v", result)
		}
		if len(result.Reasons) == 0 || result.Reasons[0] != DegradedReasonEmbeddingFailed {
			t.Fatalf("reasons = %v", result.Reasons)
		}
		entries, _ := service.Lookup(context.Background(), "user-1")
		if len(entries["m1"].Embedding) != 0 || entries["m1"].EmbeddingModel != "embed-v1" || len(entries["m1"].SearchTokens) == 0 {
			t.Fatalf("degraded entry = %+v", entries["m1"])
		}
		// A later successful sync retries the missing embedding for the same content.
		embedder.mu.Lock()
		embedder.fail = nil
		embedder.mu.Unlock()
		retry := service.SyncUser(context.Background(), "user-1", testDocs())
		if retry.Indexed != 2 || retry.Degraded != 0 {
			t.Fatalf("retry result = %+v", retry)
		}
		entries, _ = service.Lookup(context.Background(), "user-1")
		if len(entries["m1"].Embedding) != 3 {
			t.Fatalf("retried entry = %+v", entries["m1"])
		}
	})
}

func TestRebuildUserRestoresLostIndexIdempotently(t *testing.T) {
	store := NewMemoryStore()
	embedder := &fakeEmbedder{model: "embed-v1", enabled: true}
	now := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	service := NewService(store, embedder).WithNow(func() time.Time { return now })
	docs := testDocs()
	if _, err := service.RebuildUser(context.Background(), "user-1", docs); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	first, _ := service.Lookup(context.Background(), "user-1")
	if err := service.DeleteUser(context.Background(), "user-1"); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	now = now.Add(2 * time.Hour)
	if _, err := service.RebuildUser(context.Background(), "user-1", docs); err != nil {
		t.Fatalf("second rebuild: %v", err)
	}
	second, _ := service.Lookup(context.Background(), "user-1")
	if len(second) != 2 || second["m1"].ContentHash != first["m1"].ContentHash || !reflect.DeepEqual(second["m1"].SearchTokens, first["m1"].SearchTokens) || !reflect.DeepEqual(second["m1"].Embedding, first["m1"].Embedding) {
		t.Fatalf("rebuilt entries differ: first=%+v second=%+v", first, second)
	}
	before := embedder.callCount()
	result, err := service.RebuildUser(context.Background(), "user-1", docs)
	if err != nil || result.Indexed != 0 || result.Skipped != 2 || embedder.callCount() != before {
		t.Fatalf("idempotent rebuild result=%+v err=%v calls=%d->%d", result, err, before, embedder.callCount())
	}
	third, _ := service.Lookup(context.Background(), "user-1")
	if !third["m1"].IndexedAt.Equal(second["m1"].IndexedAt) {
		t.Fatalf("rebuild moved timestamp: %v -> %v", second["m1"].IndexedAt, third["m1"].IndexedAt)
	}
}

func TestServiceDeleteAndQueryEmbeddingDegradation(t *testing.T) {
	store := NewMemoryStore()
	embedder := &fakeEmbedder{model: "embed-v1", enabled: true}
	service := NewService(store, embedder)
	service.SyncUser(context.Background(), "user-1", testDocs())
	service.SyncUser(context.Background(), "user-2", []Doc{{MemoryID: "other", Kind: "taste_evidence", Text: "别的内容"}})
	if err := service.DeleteMemory(context.Background(), "user-1", "m1"); err != nil {
		t.Fatalf("delete memory: %v", err)
	}
	entries, _ := service.Lookup(context.Background(), "user-1")
	if _, exists := entries["m1"]; exists || len(entries) != 1 {
		t.Fatalf("entries after delete = %+v", entries)
	}
	other, _ := service.Lookup(context.Background(), "user-2")
	if len(other) != 1 {
		t.Fatalf("cross-user isolation broken: %+v", other)
	}

	vector, model, reason := service.QueryEmbedding(context.Background(), "高位压迫")
	if len(vector) != 3 || model != "embed-v1" || reason != "" {
		t.Fatalf("query embedding vector=%v model=%q reason=%q", vector, model, reason)
	}

	embedder.mu.Lock()
	embedder.fail = context.DeadlineExceeded
	embedder.mu.Unlock()
	vector, _, reason = service.QueryEmbedding(context.Background(), "高位压迫")
	if len(vector) != 0 || reason != DegradedReasonEmbeddingTimeout {
		t.Fatalf("timeout query embedding vector=%v reason=%q", vector, reason)
	}

	disabled := NewService(store, &fakeEmbedder{model: "embed-v1", enabled: false})
	if vector, _, reason := disabled.QueryEmbedding(context.Background(), "高位压迫"); vector != nil || reason != DegradedReasonEmbeddingNotConfigured {
		t.Fatalf("disabled embedding vector=%v reason=%q", vector, reason)
	}
}

func TestPostgresStorePersistsVectorAndTokens(t *testing.T) {
	store, databaseURL := openTestPostgresStore(t)
	if store == nil {
		return
	}
	ctx := context.Background()
	suffix := strings.ReplaceAll(time.Now().UTC().Format("20060102150405.000000000"), ".", "")
	userID := "memoryindex-pg-" + suffix
	entry := Entry{
		MemoryID: "mem-" + suffix, UserID: userID, MatchID: "match-1", Kind: "match_episode",
		ContentHash: ContentHash("西班牙 2-1 德国"), SearchText: "西班牙 2-1 德国",
		SearchTokens: Tokenize("西班牙 2-1 德国"), Embedding: []float32{0.25, -0.5, 0.75},
		EmbeddingModel: "embed-v1", EmbeddingDimensions: 3,
	}
	if err := store.Upsert(ctx, []Entry{entry}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	defer func() { _ = store.DeleteUser(context.Background(), userID) }()
	entries, err := store.ListByUser(ctx, userID)
	if err != nil || len(entries) != 1 {
		t.Fatalf("list entries=%v err=%v", entries, err)
	}
	got := entries[0]
	if got.ContentHash != entry.ContentHash || !reflect.DeepEqual(got.SearchTokens, entry.SearchTokens) || len(got.Embedding) != 3 || got.EmbeddingModel != "embed-v1" || got.EmbeddingDimensions != 3 {
		t.Fatalf("stored entry = %+v", got)
	}
	if got.Embedding[1] != -0.5 {
		t.Fatalf("embedding not round-tripped: %v", got.Embedding)
	}
	// Verify pgvector sees the stored vector through a cosine query too.
	var distance float64
	if err := store.pool.QueryRow(ctx, `SELECT 1 - (embedding <=> '[0.25,-0.5,0.75]') FROM relationship_memory_index WHERE memory_id = $1`, entry.MemoryID).Scan(&distance); err != nil {
		t.Fatalf("vector operator query: %v", err)
	}
	if distance < 0.999 {
		t.Fatalf("cosine distance = %v, want ~1", distance)
	}
	// Service sync/rebuild against PostgreSQL uses the same query surface.
	service := NewService(store, &fakeEmbedder{model: "embed-v1", enabled: true})
	docs := []Doc{{MemoryID: entry.MemoryID, MatchID: entry.MatchID, Kind: entry.Kind, Text: entry.SearchText}}
	result, err := service.RebuildUser(ctx, userID, docs)
	if err != nil || result.Degraded != 0 {
		t.Fatalf("service rebuild result=%+v err=%v", result, err)
	}
	// Cleanup uses the real database URL for consistency.
	_ = databaseURL
	if err := store.DeleteUser(ctx, userID); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	entries, _ = store.ListByUser(ctx, userID)
	if len(entries) != 0 {
		t.Fatalf("entries after delete user = %+v", entries)
	}
}

func openTestPostgresStore(t *testing.T) (*PostgresStore, string) {
	t.Helper()
	databaseURL := testDatabaseURL()
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	if err := ensureTestMigrations(ctx, databaseURL); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	store, err := OpenPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(store.Close)
	return store, databaseURL
}
