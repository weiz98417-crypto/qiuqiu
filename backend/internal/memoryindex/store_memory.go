package memoryindex

import (
	"context"
	"sort"
	"sync"
)

// MemoryStore is the in-memory derived index used by tests and memory-mode
// servers. It never replaces the relationship memory master store.
type MemoryStore struct {
	mu      sync.Mutex
	entries map[string]Entry
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{entries: make(map[string]Entry)}
}

func (s *MemoryStore) Upsert(_ context.Context, entries []Entry) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, entry := range entries {
		s.entries[entry.MemoryID] = cloneEntry(entry)
	}
	return nil
}

func (s *MemoryStore) Delete(_ context.Context, userID string, memoryIDs ...string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(memoryIDs) == 0 {
		return nil
	}
	remove := make(map[string]struct{}, len(memoryIDs))
	for _, id := range memoryIDs {
		remove[id] = struct{}{}
	}
	for id, entry := range s.entries {
		if entry.UserID == userID {
			if _, drop := remove[id]; drop {
				delete(s.entries, id)
			}
		}
	}
	return nil
}

func (s *MemoryStore) DeleteUser(_ context.Context, userID string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, entry := range s.entries {
		if entry.UserID == userID {
			delete(s.entries, id)
		}
	}
	return nil
}

func (s *MemoryStore) ListByUser(_ context.Context, userID string) ([]Entry, error) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries := make([]Entry, 0)
	for _, entry := range s.entries {
		if entry.UserID == userID {
			entries = append(entries, cloneEntry(entry))
		}
	}
	sort.Slice(entries, func(left, right int) bool {
		return entries[left].MemoryID < entries[right].MemoryID
	})
	return entries, nil
}

func cloneEntry(entry Entry) Entry {
	entry.SearchTokens = append([]string(nil), entry.SearchTokens...)
	entry.Embedding = append([]float32(nil), entry.Embedding...)
	return entry
}
