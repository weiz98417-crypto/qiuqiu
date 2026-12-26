package relationship

import (
	"context"
	"testing"
	"time"
)

func TestLifePoolHardBlocksInPlayAndEnforcesCooldownAndBudget(t *testing.T) {
	if len(DefaultFootballLifePool) < 80 {
		t.Fatalf("expected >=80 football life pool items, got %d", len(DefaultFootballLifePool))
	}
	svc := NewLifePoolService(nil)
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)

	// 1. 比赛进行中绝对禁发
	if _, ok := svc.SelectForTurn(context.Background(), "u1", "s1", true, now); ok {
		t.Fatal("life pool MUST NOT fire during in-play match")
	}

	// 2. 日常/赛前允许触发，且同会话不重复、长度<=65字符（~100 tokens）
	first, ok := svc.SelectForTurn(context.Background(), "u1", "s1", false, now)
	if !ok {
		t.Fatal("expected life pool item in off-match turn")
	}
	if len([]rune(first.Text)) > LifePoolMaxRunes {
		t.Fatalf("exceeded rune budget: %d > %d", len([]rune(first.Text)), LifePoolMaxRunes)
	}
	second, ok := svc.SelectForTurn(context.Background(), "u1", "s1", false, now.Add(time.Minute))
	if !ok || second.ID == first.ID {
		t.Fatalf("expected distinct item in same session, first=%s second=%s", first.ID, second.ID)
	}

	// 3. 7 天内跨会话也不应重复返回 first
	third, ok := svc.SelectForTurn(context.Background(), "u1", "s2", false, now.Add(3*24*time.Hour))
	if !ok || third.ID == first.ID {
		t.Fatalf("item %s violated 7-day cooldown", first.ID)
	}
}
