package memoryindex

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore persists the rebuildable derived index in
// relationship_memory_index (migration 040).
type PostgresStore struct {
	pool *pgxpool.Pool
}

func OpenPostgresStore(ctx context.Context, databaseURL string) (*PostgresStore, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &PostgresStore{pool: pool}, nil
}

func (s *PostgresStore) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

func (s *PostgresStore) Upsert(ctx context.Context, entries []Entry) error {
	if s == nil || len(entries) == 0 {
		return nil
	}
	now := time.Now().UTC()
	for _, entry := range entries {
		indexedAt := entry.IndexedAt
		if indexedAt.IsZero() {
			indexedAt = now
		}
		updatedAt := entry.UpdatedAt
		if updatedAt.IsZero() {
			updatedAt = indexedAt
		}
		tokens := entry.SearchTokens
		if tokens == nil {
			tokens = []string{}
		}
		if _, err := s.pool.Exec(ctx, `
			INSERT INTO relationship_memory_index (
				memory_id, user_id, match_id, kind, content_hash, search_text, search_tokens,
				embedding, embedding_model, embedding_dimensions, indexed_at, created_at, updated_at
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, '')::vector, $9, $10, $11, $11, $12)
			ON CONFLICT (memory_id) DO UPDATE SET
				user_id = EXCLUDED.user_id,
				match_id = EXCLUDED.match_id,
				kind = EXCLUDED.kind,
				content_hash = EXCLUDED.content_hash,
				search_text = EXCLUDED.search_text,
				search_tokens = EXCLUDED.search_tokens,
				embedding = EXCLUDED.embedding,
				embedding_model = EXCLUDED.embedding_model,
				embedding_dimensions = EXCLUDED.embedding_dimensions,
				indexed_at = EXCLUDED.indexed_at,
				updated_at = EXCLUDED.updated_at
		`, entry.MemoryID, entry.UserID, entry.MatchID, entry.Kind, entry.ContentHash,
			entry.SearchText, tokens, FormatVector(entry.Embedding), entry.EmbeddingModel,
			entry.EmbeddingDimensions, indexedAt, updatedAt); err != nil {
			return err
		}
	}
	return nil
}

func (s *PostgresStore) Delete(ctx context.Context, userID string, memoryIDs ...string) error {
	if s == nil || len(memoryIDs) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM relationship_memory_index WHERE user_id = $1 AND memory_id = ANY($2)`, userID, memoryIDs)
	return err
}

func (s *PostgresStore) DeleteUser(ctx context.Context, userID string) error {
	if s == nil {
		return nil
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM relationship_memory_index WHERE user_id = $1`, userID)
	return err
}

func (s *PostgresStore) ListByUser(ctx context.Context, userID string) ([]Entry, error) {
	if s == nil {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT memory_id, user_id, match_id, kind, content_hash, search_text, search_tokens,
			COALESCE(embedding::text, ''), embedding_model, embedding_dimensions, indexed_at, updated_at
		FROM relationship_memory_index
		WHERE user_id = $1
		ORDER BY memory_id
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := make([]Entry, 0)
	for rows.Next() {
		var entry Entry
		var embeddingText string
		if err := rows.Scan(
			&entry.MemoryID, &entry.UserID, &entry.MatchID, &entry.Kind, &entry.ContentHash,
			&entry.SearchText, &entry.SearchTokens, &embeddingText, &entry.EmbeddingModel,
			&entry.EmbeddingDimensions, &entry.IndexedAt, &entry.UpdatedAt,
		); err != nil {
			return nil, err
		}
		entry.Embedding = ParseVector(embeddingText)
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

// FormatVector renders a float vector in pgvector text format.
func FormatVector(vector []float32) string {
	if len(vector) == 0 {
		return ""
	}
	parts := make([]string, len(vector))
	for index, value := range vector {
		parts[index] = strconv.FormatFloat(float64(value), 'g', -1, 32)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// ParseVector parses pgvector text format into float32 values.
func ParseVector(text string) []float32 {
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(text, "[")
	text = strings.TrimSuffix(text, "]")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	parts := strings.Split(text, ",")
	vector := make([]float32, 0, len(parts))
	for _, part := range parts {
		value, err := strconv.ParseFloat(strings.TrimSpace(part), 32)
		if err != nil {
			return nil
		}
		vector = append(vector, float32(value))
	}
	return vector
}
