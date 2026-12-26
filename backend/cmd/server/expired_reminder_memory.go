package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"qiuqiu/internal/memory"
	"qiuqiu/internal/proactive"
)

// 过期只证明提醒未送达，不推断用户缺席；类别和归场信息进入同一份素材。
func expiredReminderMoment(reminder proactive.Reminder) memory.Moment {
	label := "赛前提醒"
	if reminder.Kind == proactive.KindFulltimeReview {
		label = "赛后复盘邀约"
	}
	occurredAt := reminder.ExpireAt.UTC()
	if occurredAt.IsZero() {
		occurredAt = time.Now().UTC()
	}
	// 绑定提醒来源，避免再次构造素材时因扫描时间变化产生新的反思主键。
	digest := sha256.Sum256([]byte(reminder.UserID + "\x00" + reminder.MatchID + "\x00" + reminder.ID))
	return memory.Moment{
		ID:         "moment_reminder_expired_" + hex.EncodeToString(digest[:16]),
		UserID:     reminder.UserID,
		MatchID:    reminder.MatchID,
		Kind:       memory.MomentUserFact,
		Content:    fmt.Sprintf("%s未送达，现已过期：%s 对 %s。", label, reminder.HomeTeam, reminder.AwayTeam),
		Importance: 0.6,
		OccurredAt: occurredAt,
	}
}
