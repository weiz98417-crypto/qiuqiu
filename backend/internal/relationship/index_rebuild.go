package relationship

import (
	"context"
	"sort"
	"time"
)

type userIDLister interface {
	ListUserIDs(ctx context.Context) ([]string, error)
}

// RebuildMemoryIndexForAllUsers rebuilds the derived relationship memory index
// for every user known to the authoritative repository. It is safe to run on
// startup and when the index table is missing or stale.
func RebuildMemoryIndexForAllUsers(ctx context.Context, repository StateRepository, sync MemoryIndexSync, now time.Time) (int, error) {
	if repository == nil || sync == nil {
		return 0, nil
	}
	lister, ok := repository.(userIDLister)
	if !ok {
		return 0, nil
	}
	userIDs, err := lister.ListUserIDs(ctx)
	if err != nil {
		return 0, err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	rebuilt := 0
	for _, userID := range userIDs {
		if err := ctx.Err(); err != nil {
			return rebuilt, err
		}
		state, err := repository.Load(ctx, userID, "")
		if err != nil {
			continue
		}
		docs := MemoryIndexDocs(state.Memories, now)
		sync.SyncUser(ctx, userID, docs)
		rebuilt++
	}
	return rebuilt, nil
}

func (r *MemoryRepository) ListUserIDs(_ context.Context) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	seen := make(map[string]bool)
	for userID := range r.relationships {
		seen[userID] = true
	}
	for _, memory := range r.memories {
		if memory.UserID != "" {
			seen[memory.UserID] = true
		}
	}
	userIDs := make([]string, 0, len(seen))
	for userID := range seen {
		userIDs = append(userIDs, userID)
	}
	sort.Strings(userIDs)
	return userIDs, nil
}
