package proactive

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/privacy"
)

func TestPostgresReminderRecoveryHonorsExpiryAndDeletionBarrier(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	migrations, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	store, err := OpenPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	privacyStore, err := privacy.OpenPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer privacyStore.Close()
	userID := fmt.Sprintf("reminder-recovery-%d", time.Now().UnixNano())
	now := time.Now().UTC()
	reminder, err := store.Append(ctx, Reminder{UserID: userID, MatchID: "reminder-match", KickoffAt: now.Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	defer store.pool.Exec(context.Background(), `DELETE FROM proactive_reminders WHERE user_id=$1`, userID)
	suppressed, err := store.SweepSuppressed(ctx, now)
	if err != nil || len(suppressed) != 1 || suppressed[0].ID != reminder.ID {
		t.Fatalf("expired sweep=%+v err=%v", suppressed, err)
	}
	if reason := RecoveryEligibility(suppressed[0], now); reason != RecoverySuppressed {
		t.Fatalf("expired reminder eligibility=%q, want suppressed", reason)
	}
	if err := store.MarkDelivered(ctx, reminder.ID); err == nil {
		t.Fatal("expired reminder was delivered after suppression")
	}
	service := privacy.NewService(privacyStore)
	if _, err := service.RequestDeletion(ctx, userID, "test"); err != nil {
		t.Fatal(err)
	}
	if err := service.WithUser(ctx, userID, func(guarded context.Context) error {
		_, err := store.AllForUser(guarded, userID)
		return err
	}); err == nil {
		t.Fatal("deleted reminder entered delivery guard")
	}
}
