package memoryindex

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	DegradedReasonEmbeddingNotConfigured = "embedding_not_configured"
	DegradedReasonEmbeddingFailed        = "embedding_failed"
	DegradedReasonEmbeddingTimeout       = "embedding_timeout"
	DegradedReasonEmbeddingCircuitOpen   = "embedding_circuit_open"
	DegradedReasonEmbeddingInvalid       = "embedding_invalid_response"
	DegradedReasonIndexUnavailable       = "index_unavailable"
	DegradedReasonIndexWriteFailed       = "index_write_failed"

	defaultEmbedTimeout   = 3 * time.Second
	defaultEmbedBatchSize = 16
	defaultEmbedWorkers   = 2
)

// Doc is the derived-index view of one authoritative relationship memory.
type Doc struct {
	MemoryID string
	UserID   string
	MatchID  string
	Kind     string
	Text     string
}

// Entry is one row in the derived index. Embedding may be nil when the
// provider is unavailable; lexical fields are always populated.
type Entry struct {
	MemoryID            string
	UserID              string
	MatchID             string
	Kind                string
	ContentHash         string
	SearchText          string
	SearchTokens        []string
	Embedding           []float32
	EmbeddingModel      string
	EmbeddingDimensions int
	IndexedAt           time.Time
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// Store persists derived index entries. It is intentionally separate from the
// relationship memory master repository.
type Store interface {
	Upsert(ctx context.Context, entries []Entry) error
	Delete(ctx context.Context, userID string, memoryIDs ...string) error
	DeleteUser(ctx context.Context, userID string) error
	ListByUser(ctx context.Context, userID string) ([]Entry, error)
}

// Embedder is the embedding provider surface used by index synchronization
// and query-side vector scoring.
type Embedder interface {
	Configured() bool
	Model() string
	EmbedBatch(ctx context.Context, inputs []string) ([]EmbedResult, error)
}

// EmbedResult mirrors one provider vector without exposing provider secrets.
type EmbedResult struct {
	Vector     []float32
	Model      string
	Dimensions int
}

// SyncResult reports what a synchronization pass changed and degraded.
type SyncResult struct {
	Indexed  int      `json:"indexed"`
	Skipped  int      `json:"skipped"`
	Deleted  int      `json:"deleted"`
	Degraded int      `json:"degraded"`
	Reasons  []string `json:"reasons,omitempty"`
	Errors   []string `json:"errors,omitempty"`
}

// Service synchronizes derived index entries from authoritative memories and
// serves index lookups / query embeddings for hybrid recall.
type Service struct {
	store         Store
	embedder      Embedder
	embedTimeout  time.Duration
	batchSize     int
	maxConcurrent int
	now           func() time.Time
}

func NewService(store Store, embedder Embedder) *Service {
	return &Service{
		store:         store,
		embedder:      embedder,
		embedTimeout:  defaultEmbedTimeout,
		batchSize:     defaultEmbedBatchSize,
		maxConcurrent: defaultEmbedWorkers,
		now:           func() time.Time { return time.Now().UTC() },
	}
}

func (s *Service) WithEmbedTimeout(timeout time.Duration) *Service {
	if s != nil && timeout > 0 {
		s.embedTimeout = timeout
	}
	return s
}

func (s *Service) WithBatchSize(size int) *Service {
	if s != nil && size > 0 {
		s.batchSize = size
	}
	return s
}

func (s *Service) WithMaxConcurrent(workers int) *Service {
	if s != nil && workers > 0 {
		s.maxConcurrent = workers
	}
	return s
}

func (s *Service) WithNow(now func() time.Time) *Service {
	if s != nil && now != nil {
		s.now = now
	}
	return s
}

func (s *Service) EmbedderConfigured() bool {
	return s != nil && s.embedder != nil && s.embedder.Configured()
}

func (s *Service) Model() string {
	if s == nil || s.embedder == nil {
		return ""
	}
	return strings.TrimSpace(s.embedder.Model())
}

func (s *Service) nowTime() time.Time {
	if s != nil && s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

// SyncUser replaces the derived index view for one user with the active docs
// provided by the authoritative memory store. It deletes stale rows, skips
// content-hash matches, embeds only changed content (or a changed model), and
// never fails hard on provider errors.
func (s *Service) SyncUser(ctx context.Context, userID string, docs []Doc) SyncResult {
	result, _ := s.syncUser(ctx, userID, docs)
	return result
}

// RebuildUser rebuilds the derived index for one user from authoritative docs.
// It is idempotent: unchanged rows keep their hashes, tokens and timestamps.
func (s *Service) RebuildUser(ctx context.Context, userID string, docs []Doc) (SyncResult, error) {
	return s.syncUser(ctx, userID, docs)
}

func (s *Service) syncUser(ctx context.Context, userID string, docs []Doc) (SyncResult, error) {
	userID = strings.TrimSpace(userID)
	result := SyncResult{}
	if s == nil || s.store == nil {
		result.Degraded = len(docs)
		result.Reasons = append(result.Reasons, DegradedReasonIndexUnavailable)
		return result, nil
	}
	if userID == "" {
		return result, errors.New("memory index user id is required")
	}
	normalized := dedupeDocs(userID, docs)
	var firstErr error

	existingList, listErr := s.store.ListByUser(ctx, userID)
	existing := make(map[string]Entry, len(existingList))
	if listErr != nil {
		firstErr = listErr
		result.Errors = append(result.Errors, "index list failed")
		result.Reasons = append(result.Reasons, DegradedReasonIndexUnavailable)
	} else {
		for _, entry := range existingList {
			if entry.UserID == userID {
				existing[entry.MemoryID] = entry
			}
		}
	}

	desired := make(map[string]bool, len(normalized))
	for _, doc := range normalized {
		desired[doc.MemoryID] = true
	}
	stale := make([]string, 0)
	for id := range existing {
		if !desired[id] {
			stale = append(stale, id)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		if err := s.store.Delete(ctx, userID, stale...); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			result.Errors = append(result.Errors, "index delete failed")
			result.Reasons = append(result.Reasons, DegradedReasonIndexWriteFailed)
		} else {
			result.Deleted += len(stale)
		}
	}

	embedderConfigured := s.EmbedderConfigured()
	model := s.Model()
	now := s.nowTime()
	entries := make([]Entry, len(normalized))
	changed := make([]bool, len(normalized))
	toEmbed := make([]int, 0)

	for index, doc := range normalized {
		searchText := strings.TrimSpace(doc.Text)
		tokens := Tokenize(searchText)
		hash := ContentHash(searchText)
		next := Entry{
			MemoryID:     doc.MemoryID,
			UserID:       userID,
			MatchID:      doc.MatchID,
			Kind:         doc.Kind,
			ContentHash:  hash,
			SearchText:   searchText,
			SearchTokens: tokens,
			IndexedAt:    now,
			UpdatedAt:    now,
		}
		previous, found := existing[doc.MemoryID]
		if found && previous.UserID == userID && previous.ContentHash == hash &&
			previous.SearchText == searchText && stringSlicesEqual(previous.SearchTokens, tokens) {
			next.CreatedAt = previous.CreatedAt
			next.IndexedAt = previous.IndexedAt
			next.UpdatedAt = previous.UpdatedAt
			if len(previous.Embedding) > 0 && (!embedderConfigured || previous.EmbeddingModel == model) {
				next.Embedding = append([]float32(nil), previous.Embedding...)
				next.EmbeddingModel = previous.EmbeddingModel
				next.EmbeddingDimensions = previous.EmbeddingDimensions
				entries[index] = next
				result.Skipped++
				continue
			}
			if !embedderConfigured {
				next.Embedding = append([]float32(nil), previous.Embedding...)
				next.EmbeddingModel = previous.EmbeddingModel
				next.EmbeddingDimensions = previous.EmbeddingDimensions
				entries[index] = next
				result.Skipped++
				continue
			}
			// Content is unchanged but the current embedding model has no
			// usable vector yet (first run or model switch): re-embed.
			next.IndexedAt = now
			next.UpdatedAt = now
			next.EmbeddingModel = model
			entries[index] = next
			changed[index] = true
			toEmbed = append(toEmbed, index)
			continue
		}
		if found {
			next.CreatedAt = previous.CreatedAt
		}
		if embedderConfigured {
			next.EmbeddingModel = model
			toEmbed = append(toEmbed, index)
		} else {
			result.Degraded++
			result.Reasons = append(result.Reasons, DegradedReasonEmbeddingNotConfigured)
		}
		entries[index] = next
		changed[index] = true
	}

	if len(toEmbed) > 0 {
		s.embedEntries(ctx, entries, toEmbed, model, &result)
	}

	upserts := make([]Entry, 0, len(normalized))
	for index := range entries {
		if changed[index] {
			upserts = append(upserts, entries[index])
		}
	}
	if len(upserts) > 0 {
		if err := s.store.Upsert(ctx, upserts); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			result.Errors = append(result.Errors, "index upsert failed")
			result.Reasons = append(result.Reasons, DegradedReasonIndexWriteFailed)
			result.Degraded += len(upserts)
		} else {
			result.Indexed += len(upserts)
		}
	}
	result.Reasons = compactStrings(result.Reasons)
	return result, firstErr
}

func (s *Service) embedEntries(ctx context.Context, entries []Entry, indexes []int, model string, result *SyncResult) {
	if len(indexes) == 0 || s.embedder == nil || !s.embedder.Configured() {
		return
	}
	batchSize := s.batchSize
	if batchSize <= 0 {
		batchSize = defaultEmbedBatchSize
	}
	workers := s.maxConcurrent
	if workers <= 0 {
		workers = 1
	}
	type batch struct {
		indexes []int
		inputs  []string
	}
	batches := make([]batch, 0, (len(indexes)+batchSize-1)/batchSize)
	for start := 0; start < len(indexes); start += batchSize {
		end := start + batchSize
		if end > len(indexes) {
			end = len(indexes)
		}
		chunkIndexes := append([]int(nil), indexes[start:end]...)
		inputs := make([]string, len(chunkIndexes))
		for i, entryIndex := range chunkIndexes {
			inputs[i] = entries[entryIndex].SearchText
		}
		batches = append(batches, batch{indexes: chunkIndexes, inputs: inputs})
	}
	semaphore := make(chan struct{}, workers)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, current := range batches {
		current := current
		wg.Add(1)
		go func() {
			defer wg.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			timeout := s.embedTimeout
			if timeout <= 0 {
				timeout = defaultEmbedTimeout
			}
			embedCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			results, err := s.embedder.EmbedBatch(embedCtx, current.inputs)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				reason := classifyEmbeddingFailure(err, embedCtx, fallbackForSyncError(err))
				for _, entryIndex := range current.indexes {
					entries[entryIndex].Embedding = nil
					entries[entryIndex].EmbeddingModel = model
					entries[entryIndex].EmbeddingDimensions = 0
					result.Degraded++
				}
				result.Reasons = append(result.Reasons, reason)
				return
			}
			if len(results) != len(current.indexes) {
				for _, entryIndex := range current.indexes {
					entries[entryIndex].Embedding = nil
					entries[entryIndex].EmbeddingModel = model
					entries[entryIndex].EmbeddingDimensions = 0
					result.Degraded++
				}
				result.Reasons = append(result.Reasons, DegradedReasonEmbeddingInvalid)
				return
			}
			for i, entryIndex := range current.indexes {
				vector := results[i].Vector
				if len(vector) == 0 {
					entries[entryIndex].Embedding = nil
					entries[entryIndex].EmbeddingModel = model
					entries[entryIndex].EmbeddingDimensions = 0
					result.Degraded++
					result.Reasons = append(result.Reasons, DegradedReasonEmbeddingInvalid)
					continue
				}
				resultModel := strings.TrimSpace(results[i].Model)
				if resultModel == "" {
					resultModel = model
				}
				entries[entryIndex].Embedding = append([]float32(nil), vector...)
				entries[entryIndex].EmbeddingModel = resultModel
				entries[entryIndex].EmbeddingDimensions = len(vector)
			}
		}()
	}
	wg.Wait()
}

// Lookup returns the current derived index entries for one user.
func (s *Service) Lookup(ctx context.Context, userID string) (map[string]Entry, error) {
	if s == nil || s.store == nil {
		return nil, errors.New("memory index store is not configured")
	}
	entries, err := s.store.ListByUser(ctx, strings.TrimSpace(userID))
	if err != nil {
		return nil, err
	}
	byID := make(map[string]Entry, len(entries))
	for _, entry := range entries {
		byID[entry.MemoryID] = entry
	}
	return byID, nil
}

// DeleteMemory removes one memory from the derived index.
func (s *Service) DeleteMemory(ctx context.Context, userID, memoryID string) error {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.Delete(ctx, strings.TrimSpace(userID), strings.TrimSpace(memoryID))
}

// DeleteUser removes the whole derived index for one user.
func (s *Service) DeleteUser(ctx context.Context, userID string) error {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.DeleteUser(ctx, strings.TrimSpace(userID))
}

// QueryEmbedding embeds one user query for vector recall. It returns a
// degraded reason instead of an error when unavailable.
func (s *Service) QueryEmbedding(ctx context.Context, text string) ([]float32, string, string) {
	if !s.EmbedderConfigured() {
		return nil, s.Model(), DegradedReasonEmbeddingNotConfigured
	}
	if strings.TrimSpace(text) == "" {
		return nil, s.Model(), DegradedReasonEmbeddingInvalid
	}
	timeout := s.embedTimeout
	if timeout <= 0 {
		timeout = defaultEmbedTimeout
	}
	embedCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	results, err := s.embedder.EmbedBatch(embedCtx, []string{text})
	if err != nil {
		return nil, s.Model(), classifyEmbeddingFailure(err, embedCtx, DegradedReasonEmbeddingFailed)
	}
	if len(results) != 1 || len(results[0].Vector) == 0 {
		return nil, s.Model(), DegradedReasonEmbeddingInvalid
	}
	model := strings.TrimSpace(results[0].Model)
	if model == "" {
		model = s.Model()
	}
	return append([]float32(nil), results[0].Vector...), model, ""
}

func dedupeDocs(userID string, docs []Doc) []Doc {
	byID := make(map[string]Doc, len(docs))
	for _, doc := range docs {
		doc.MemoryID = strings.TrimSpace(doc.MemoryID)
		if doc.MemoryID == "" {
			continue
		}
		doc.UserID = userID
		doc.Kind = strings.TrimSpace(doc.Kind)
		byID[doc.MemoryID] = doc
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	normalized := make([]Doc, 0, len(ids))
	for _, id := range ids {
		normalized = append(normalized, byID[id])
	}
	return normalized
}

func classifyEmbeddingFailure(err error, ctx context.Context, fallback string) string {
	if ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return DegradedReasonEmbeddingTimeout
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return DegradedReasonEmbeddingTimeout
	}
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "timeout") || strings.Contains(message, "deadline"):
		return DegradedReasonEmbeddingTimeout
	case strings.Contains(message, "circuit") || strings.Contains(message, "unavailable"):
		return DegradedReasonEmbeddingCircuitOpen
	case strings.Contains(message, "invalid response") || strings.Contains(message, "malformed"):
		return DegradedReasonEmbeddingInvalid
	default:
		if fallback != "" {
			return fallback
		}
		return DegradedReasonEmbeddingFailed
	}
}

func fallbackForSyncError(err error) string {
	if err == nil {
		return DegradedReasonEmbeddingFailed
	}
	return DegradedReasonEmbeddingFailed
}

func stringSlicesEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func compactStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}
