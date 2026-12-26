package main

import (
	"context"
	"log"
	"time"

	"qiuqiu/internal/journal"
	"qiuqiu/internal/privacy"
)

func runJournalRecovery(ctx context.Context, store *journal.PostgresStore, service *journalService, lifecycle *privacy.Service) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		err := store.RunRecovery(ctx, func(jobCtx context.Context, userID, matchID string) (bool, error) {
			eligible := false
			err := lifecycle.WithUser(jobCtx, userID, func(guarded context.Context) error {
				var generationErr error
				eligible, generationErr = service.generatePostMatch(guarded, userID, matchID)
				return generationErr
			})
			return eligible, err
		})
		if err != nil && ctx.Err() == nil {
			log.Printf("journal recovery: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
