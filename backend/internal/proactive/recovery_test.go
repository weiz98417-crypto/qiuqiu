package proactive

import (
	"testing"
	"time"
)

func TestRecoveryEligibilityHonorsStateAndWindow(t *testing.T) {
	now := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
	base := Reminder{DeliverAt: now.Add(-time.Minute), ExpireAt: now.Add(time.Minute), Status: StatusPending}
	if got := RecoveryEligibility(base, now); got != RecoveryEligible {
		t.Fatalf("pending due reminder = %q, want %q", got, RecoveryEligible)
	}
	base.Status = StatusDelivered
	if got := RecoveryEligibility(base, now); got != RecoveryDelivered {
		t.Fatalf("delivered reminder = %q, want %q", got, RecoveryDelivered)
	}
	base.Status = StatusSuppressed
	if got := RecoveryEligibility(base, now); got != RecoverySuppressed {
		t.Fatalf("suppressed reminder = %q, want %q", got, RecoverySuppressed)
	}
	base.Status = StatusPending
	base.ExpireAt = now
	if got := RecoveryEligibility(base, now); got != RecoveryExpired {
		t.Fatalf("expired reminder = %q, want %q", got, RecoveryExpired)
	}
	base.ExpireAt = now.Add(time.Minute)
	base.DeliverAt = now.Add(time.Minute)
	if got := RecoveryEligibility(base, now); got != RecoveryInvalid {
		t.Fatalf("future reminder = %q, want %q", got, RecoveryInvalid)
	}
}

func TestReminderRecoveryBusQueuesOnlyCurrentOnlineIdentity(t *testing.T) {
	bus := NewReminderRecoveryBus()
	userID := "user-1"
	items, release := bus.Subscribe(func() string { return userID })
	defer release()
	if got := bus.Request("other", "rem-1"); got != 0 {
		t.Fatalf("other user queued=%d, want zero", got)
	}
	if got := bus.Request(userID, "rem-1"); got != 1 {
		t.Fatalf("online user queued=%d, want one", got)
	}
	if got := bus.Request(userID, "rem-2"); got != 0 {
		t.Fatalf("full online queue accepted=%d, want zero", got)
	}
	select {
	case reminderID := <-items:
		if reminderID != "rem-1" {
			t.Fatalf("queued reminder=%q, want rem-1", reminderID)
		}
	case <-time.After(time.Second):
		t.Fatal("online reminder was not queued")
	}
	release()
	if got := bus.Request(userID, "rem-3"); got != 0 {
		t.Fatalf("released connection queued=%d, want zero", got)
	}
}
