package proactive

import "time"

type RecoveryReason string

const (
	RecoveryEligible   RecoveryReason = "eligible"
	RecoveryDelivered  RecoveryReason = "already_delivered"
	RecoverySuppressed RecoveryReason = "suppressed"
	RecoveryExpired    RecoveryReason = "expired"
	RecoveryInvalid    RecoveryReason = "invalid_window"
)

func RecoveryEligibility(reminder Reminder, now time.Time) RecoveryReason {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	switch reminder.Status {
	case StatusDelivered:
		return RecoveryDelivered
	case StatusSuppressed:
		return RecoverySuppressed
	case StatusPending:
		if reminder.DeliverAt.IsZero() || reminder.ExpireAt.IsZero() || !reminder.ExpireAt.After(reminder.DeliverAt) {
			return RecoveryInvalid
		}
		if !now.Before(reminder.ExpireAt) {
			return RecoveryExpired
		}
		if now.Before(reminder.DeliverAt) {
			return RecoveryInvalid
		}
		return RecoveryEligible
	default:
		return RecoveryInvalid
	}
}
