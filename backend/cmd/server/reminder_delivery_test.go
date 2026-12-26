package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/conversation"
	"qiuqiu/internal/proactive"
)

// 走实际到点扫描、队列和统一投递：复盘提醒不能因共用提醒簿被误读为赛前提醒。
func TestDueReminderDeliveryUsesReminderKind(t *testing.T) {
	now := time.Now().UTC()
	for _, test := range []struct {
		name    string
		kind    string
		anchor  time.Time
		want    string
		exclude string
	}{
		{name: "pre-match", kind: proactive.KindPreMatch, anchor: now.Add(10 * time.Minute), want: "快开球了"},
		{name: "fulltime-review", kind: proactive.KindFulltimeReview, anchor: now.Add(-20 * time.Minute), want: "刚看完这场", exclude: "开球"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			store := &reminderDeliveryTestStore{Store: proactive.NewMemoryStore(), delivered: make(chan string, 1)}
			reminder, err := store.Append(ctx, proactive.Reminder{
				UserID: "user-reminder", MatchID: "match-reminder", HomeTeam: "利物浦", AwayTeam: "切尔西",
				KickoffAt: test.anchor, Timezone: "UTC", Kind: test.kind,
			})
			if err != nil {
				t.Fatalf("append reminder: %v", err)
			}
			sink := &collectingResponseSink{}
			scheduler := conversation.NewScheduler(ctx, conversation.Config{})
			defer scheduler.Close()
			connection := &watchConnection{
				deps: watchDeps{reminders: store}, connectionCtx: ctx, scheduler: scheduler,
				responseDelivery: conversation.NewResponseDeliveryService(sink, nil, newReplyDeliveryTracker(), nil),
			}
			connection.submitDueReminders(reminder.UserID)
			select {
			case deliveredID := <-store.delivered:
				if deliveredID != reminder.ID {
					t.Fatalf("delivered reminder = %q, want %q", deliveredID, reminder.ID)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("due reminder was not delivered")
			}
			if !strings.Contains(sink.reply.Text, test.want) || !strings.Contains(sink.reply.Text, "利物浦 对 切尔西") {
				t.Fatalf("delivered reply = %q", sink.reply.Text)
			}
			if test.exclude != "" && strings.Contains(sink.reply.Text, test.exclude) {
				t.Fatalf("review invitation contains pre-match wording: %q", sink.reply.Text)
			}
			if sink.reply.Source != "reminder" || sink.reply.DeliveryKey != "reminder:"+reminder.ID {
				t.Fatalf("reminder delivery metadata = %+v", sink.reply)
			}
			pending, err := store.PendingForUser(ctx, reminder.UserID)
			if err != nil || len(pending) != 0 {
				t.Fatalf("delivered reminder still pending: %v, %v", pending, err)
			}
		})
	}
}

type reminderDeliveryTestStore struct {
	proactive.Store
	delivered chan string
}

func (store *reminderDeliveryTestStore) MarkDelivered(ctx context.Context, id string) error {
	if err := store.Store.MarkDelivered(ctx, id); err != nil {
		return err
	}
	store.delivered <- id
	return nil
}
