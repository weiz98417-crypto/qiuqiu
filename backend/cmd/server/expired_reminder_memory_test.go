package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/memory"
	"qiuqiu/internal/proactive"
)

// 走提醒过期扫描到观察入口，核查复盘类别与比赛归属不会在素材化时丢失。
func TestExpiredReminderMemoryKeepsKindAndAttribution(t *testing.T) {
	now := time.Now().UTC()
	for _, test := range []struct {
		name   string
		kind   string
		anchor time.Time
		want   string
	}{
		{name: "pre-match", kind: proactive.KindPreMatch, anchor: now.Add(-time.Hour), want: "赛前提醒"},
		{name: "fulltime-review", kind: proactive.KindFulltimeReview, anchor: now.Add(-3 * time.Hour), want: "赛后复盘邀约"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			store := proactive.NewMemoryStore()
			reminder, err := store.Append(ctx, proactive.Reminder{
				UserID: "user-expired-reminder", MatchID: "match-expired-reminder",
				HomeTeam: "利物浦", AwayTeam: "切尔西", KickoffAt: test.anchor, Kind: test.kind,
			})
			if err != nil {
				t.Fatal(err)
			}
			memories := memory.NewFake()
			observed := make(chan proactive.Reminder, 1)
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				proactive.SweepLoop(ctx, store, func(ctx context.Context, expired proactive.Reminder) {
					_ = memories.Observe(ctx, expiredReminderMoment(expired))
					observed <- expired
					cancel()
				}, 10*time.Millisecond)
			}()
			select {
			case expired := <-observed:
				if expired.ID != reminder.ID || expired.Status != proactive.StatusSuppressed {
					t.Fatalf("materialized reminder = %+v", expired)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("expired reminder was not materialized")
			}
			<-stopped
			moments := memories.Moments()
			if len(moments) != 1 {
				t.Fatalf("observed moments = %+v", moments)
			}
			moment := moments[0]
			if !strings.Contains(moment.Content, test.want) || !strings.Contains(moment.Content, "未送达") || !strings.Contains(moment.Content, "利物浦 对 切尔西") {
				t.Fatalf("expired reminder memory = %q", moment.Content)
			}
			if test.kind == proactive.KindFulltimeReview && strings.Contains(moment.Content, "赛前") {
				t.Fatalf("review expiry recorded as pre-match: %q", moment.Content)
			}
			if strings.Contains(moment.Content, "没等到你") {
				t.Fatalf("undelivered reminder invented user absence: %q", moment.Content)
			}
			if moment.ID == "" || moment.UserID != reminder.UserID || moment.MatchID != reminder.MatchID || !moment.OccurredAt.Equal(reminder.ExpireAt) {
				t.Fatalf("expired reminder provenance = %+v, reminder = %+v", moment, reminder)
			}

			// 同一提醒重复构造仍是同一条素材，归入原比赛的反思不会产生重复。
			reflections := memory.NewMemoryReflectionStore()
			for _, material := range []memory.Moment{moment, expiredReminderMoment(reminder)} {
				if err := reflections.AddReflectionMoment(context.Background(), material); err != nil {
					t.Fatal(err)
				}
			}
			task, claimed, err := reflections.ClaimReflection(context.Background(), reminder.UserID, reminder.MatchID, "post_match", now)
			if err != nil || !claimed || len(task.Moments) != 1 || task.Moments[0].ID != moment.ID {
				t.Fatalf("match reflection = %+v, claimed=%v, err=%v", task, claimed, err)
			}
		})
	}
}
