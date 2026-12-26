package memory

import (
	"context"
	"sort"
	"strings"
	"time"
)

// recallPortrait applies the same authoritative slots as Portrait before
// ranking. A failed remote edit must not restore stale synthesis via Recall.
func (queue *Queue) recallPortrait(ctx context.Context, query Query) []Recall {
	if err := queue.portraits.Check(ctx, query.UserID); err != nil {
		return nil
	}
	overlays, err := queue.portraits.CurrentPortrait(ctx, query.UserID)
	if err != nil {
		// Without the local authority we cannot distinguish a stale remote
		// slot from one the user deliberately edited or forgot.
		return nil
	}
	var entries []PortraitEntry
	if portrait, err := queue.adapter.Portrait(ctx, query.UserID); err == nil {
		entries = portrait.Entries
	}
	entries = ResolvePortrait(entries, overlays)
	limit := query.Limit
	if limit <= 0 {
		limit = defaultRecallLimit
	}
	if limit > maxRecallLimit {
		limit = maxRecallLimit
	}
	recalls := make([]Recall, 0, len(entries))
	for _, entry := range entries {
		content := strings.TrimSpace(entry.Content)
		if content == "" {
			continue
		}
		profile := profileEntry{Content: content, UpdatedAt: entry.UpdatedAt.Format(time.RFC3339Nano)}
		profile.Attributes.Topic = entry.Topic
		profile.Attributes.SubTopic = entry.SubTopic
		source := profileSource(profile)
		if entry.Source == PortraitSourceUser {
			source = "portrait://local/" + entry.Topic + "/" + entry.SubTopic
		}
		recalls = append(recalls, Recall{Content: content, Importance: entryImportance(profile), OccurredAt: entry.UpdatedAt, Source: source, Score: recallWeight(query.Focus, profile, query.DecayDays)})
	}
	sort.SliceStable(recalls, func(left, right int) bool {
		if recalls[left].Score != recalls[right].Score {
			return recalls[left].Score > recalls[right].Score
		}
		return recalls[left].OccurredAt.After(recalls[right].OccurredAt)
	})
	if len(recalls) > limit {
		recalls = recalls[:limit]
	}
	return recalls
}
