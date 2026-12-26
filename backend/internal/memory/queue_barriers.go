package memory

import "context"

func (queue *Queue) Recall(ctx context.Context, query Query) []Recall {
	var recalls []Recall
	if err := queue.withUserBarrier(ctx, query.UserID, func(guarded context.Context) error {
		recalls = queue.recall(guarded, query)
		return nil
	}); err != nil {
		return nil
	}
	return recalls
}

func (queue *Queue) Portrait(ctx context.Context, userID string) (Portrait, error) {
	var portrait Portrait
	err := queue.withUserBarrier(ctx, userID, func(guarded context.Context) error {
		var readErr error
		portrait, readErr = queue.portrait(guarded, userID)
		return readErr
	})
	return portrait, err
}

func (queue *Queue) SetPortraitEntry(ctx context.Context, userID, topic, subTopic, content, entryID string) (PortraitEntry, error) {
	var entry PortraitEntry
	err := queue.withUserBarrier(ctx, userID, func(guarded context.Context) error {
		var writeErr error
		entry, writeErr = queue.setPortraitEntry(guarded, userID, topic, subTopic, content, entryID)
		return writeErr
	})
	return entry, err
}

func (queue *Queue) ForgetPortraitEntry(ctx context.Context, userID, topic, subTopic, entryID string) error {
	return queue.withUserBarrier(ctx, userID, func(guarded context.Context) error {
		return queue.forgetPortraitEntry(guarded, userID, topic, subTopic, entryID)
	})
}

func (queue *Queue) ForgetPortrait(ctx context.Context, userID string) error {
	return queue.withUserBarrier(ctx, userID, func(guarded context.Context) error {
		return queue.forgetPortrait(guarded, userID)
	})
}

func (queue *Queue) Threads(ctx context.Context, userID string) ([]Thread, error) {
	var threads []Thread
	err := queue.withUserBarrier(ctx, userID, func(guarded context.Context) error {
		var readErr error
		threads, readErr = queue.threadsForUser(guarded, userID)
		return readErr
	})
	return threads, err
}

func (queue *Queue) OpenThreads(ctx context.Context, userID string) ([]Thread, error) {
	var threads []Thread
	err := queue.withUserBarrier(ctx, userID, func(guarded context.Context) error {
		var readErr error
		threads, readErr = queue.openThreads(guarded, userID)
		return readErr
	})
	return threads, err
}

func (queue *Queue) AppendThread(ctx context.Context, thread Thread) (Thread, error) {
	var appended Thread
	err := queue.withUserBarrier(ctx, thread.UserID, func(guarded context.Context) error {
		var writeErr error
		appended, writeErr = queue.appendThread(guarded, thread)
		return writeErr
	})
	return appended, err
}

func (queue *Queue) ListMoments(ctx context.Context, userID string, limit, offset int) ([]Moment, error) {
	var moments []Moment
	err := queue.withUserBarrier(ctx, userID, func(guarded context.Context) error {
		var readErr error
		moments, readErr = queue.listMoments(guarded, userID, limit, offset)
		return readErr
	})
	return moments, err
}

func (queue *Queue) ForgetMoment(ctx context.Context, userID, momentID string) error {
	return queue.withUserBarrier(ctx, userID, func(guarded context.Context) error {
		return queue.forgetMoment(guarded, userID, momentID)
	})
}

func (queue *Queue) ListMomentsForMatch(ctx context.Context, userID, matchID string, limit int) ([]Moment, error) {
	var moments []Moment
	err := queue.withUserBarrier(ctx, userID, func(guarded context.Context) error {
		if queue == nil {
			return nil
		}
		lister, ok := queue.vectorStore.(MatchMomentLister)
		if !ok {
			return nil
		}
		var readErr error
		moments, readErr = lister.ListMomentsForMatch(guarded, userID, matchID, limit)
		return readErr
	})
	return moments, err
}
