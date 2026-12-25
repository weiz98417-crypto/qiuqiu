package memory

import "context"

type UserMemoryPurger interface {
	PurgeUser(context.Context, string) error
}

func (fake *Fake) PurgeUser(ctx context.Context, userID string) error {
	if fake == nil {
		return nil
	}
	fake.mu.Lock()
	moments := fake.moments[:0]
	for _, moment := range fake.moments {
		if moment.UserID != userID {
			moments = append(moments, moment)
		}
	}
	fake.moments = moments
	threads := fake.threads[:0]
	for _, thread := range fake.threads {
		if thread.UserID != userID {
			threads = append(threads, thread)
		}
	}
	fake.threads = threads
	delete(fake.portraits, userID)
	overlays := fake.overlays
	fake.mu.Unlock()
	if purger, exists := overlays.(UserMemoryPurger); exists {
		return purger.PurgeUser(ctx, userID)
	}
	return nil
}

func (overlays *MemoryPortraitOverlays) PurgeUser(_ context.Context, userID string) error {
	if overlays == nil {
		return nil
	}
	overlays.mu.Lock()
	delete(overlays.rows, userID)
	overlays.mu.Unlock()
	return nil
}

func (vectors *MemoryVectorStore) PurgeUser(_ context.Context, userID string) error {
	if vectors == nil {
		return nil
	}
	vectors.mu.Lock()
	retained := vectors.vectors[:0]
	for _, vector := range vectors.vectors {
		if vector.moment.UserID != userID {
			retained = append(retained, vector)
		}
	}
	vectors.vectors = retained
	vectors.mu.Unlock()
	return nil
}

func (vectors *PostgresVectorStore) PurgeUser(ctx context.Context, userID string) error {
	if vectors == nil || vectors.pool == nil {
		return ErrUnavailable
	}
	_, err := vectors.pool.Exec(ctx, `DELETE FROM embedding_moments WHERE user_id=$1`, userID)
	return err
}

func (threads *PostgresThreads) PurgeUser(ctx context.Context, userID string) error {
	if threads == nil || threads.pool == nil {
		return ErrUnavailable
	}
	_, err := threads.pool.Exec(ctx, `DELETE FROM open_threads WHERE user_id=$1`, userID)
	return err
}

func (records *PostgresRecords) PurgeUser(ctx context.Context, userID string) error {
	if records == nil || records.pool == nil {
		return ErrUnavailable
	}
	transaction, err := records.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer transaction.Rollback(ctx)
	for _, table := range []string{"memory_reflection_state", "memory_citations", "memory_backlog", "memory_extraction_audit", "memory_reflection_audit", "portrait_overlays"} {
		if _, err := transaction.Exec(ctx, `DELETE FROM `+table+` WHERE user_id=$1`, userID); err != nil {
			return err
		}
	}
	return transaction.Commit(ctx)
}
