package memory

import (
	"context"
	"os"
	"testing"
	"time"

	"qiuqiu/internal/privacy"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestAffectiveMemoryAndLifePoolPrivacyErasureZeroResidue 是阶段 3 隐私不变量硬门禁：
// 验证写入 user_affective_memories 与 user_lifepool_cooldowns 后，执行 privacy.ProcessDeletion
// 必须清空两表零残留，且后续写屏障拒绝再写入。
func TestAffectiveMemoryAndLifePoolPrivacyErasureZeroResidue(t *testing.T) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set; skipping live postgres privacy erasure test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("pgxpool: %v", err)
	}
	defer pool.Close()

	// Ensure 068 applied
	if raw, err := os.ReadFile("../../migrations/068_affective_memory_and_lifepool.sql"); err == nil {
		if _, err := pool.Exec(ctx, string(raw)); err != nil {
			t.Fatalf("apply 068: %v", err)
		}
	}

	userID := "privacy-test-affective-user"
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM privacy_tombstones WHERE user_id = $1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM user_affective_memories WHERE user_id = $1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM user_lifepool_cooldowns WHERE user_id = $1`, userID)
	}()
	_, _ = pool.Exec(ctx, `DELETE FROM privacy_tombstones WHERE user_id = $1`, userID)

	affStore := NewAffectiveStoreFromPool(pool)
	id, err := affStore.Record(ctx, AffectiveMemory{
		UserID:     userID,
		MemoryKind: "affective",
		Category:   "preference",
		Topic:      "主队",
		Content:    "支持利物浦",
		WarmthTier: 3,
		Importance: 5,
		SourceType: "user_explicit",
	}, 0.95)
	if err != nil || id <= 0 {
		t.Fatalf("Record affective memory failed: id=%d err=%v", id, err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO user_lifepool_cooldowns (user_id, item_id, session_id, used_at)
		VALUES ($1, 'lp-01', 's-test', now())
		ON CONFLICT (user_id, item_id) DO NOTHING
	`, userID); err != nil {
		t.Fatalf("insert cooldown: %v", err)
	}

	// Sleep-time consolidation sanity
	rep, err := affStore.RunSleepTimeConsolidation(ctx, time.Now().UTC())
	if err != nil || rep.Scanned == 0 {
		t.Fatalf("RunSleepTimeConsolidation: rep=%+v err=%v", rep, err)
	}

	// Trigger full privacy deletion
	pStore, err := privacy.OpenPostgresStore(ctx, dbURL)
	if err != nil {
		t.Fatalf("open privacy store: %v", err)
	}
	defer pStore.Close()

	if _, err := pStore.RequestDeletion(ctx, userID, "user_request"); err != nil {
		t.Fatalf("RequestDeletion: %v", err)
	}
	if err := pStore.ProcessDeletion(ctx, userID); err != nil {
		t.Fatalf("ProcessDeletion: %v", err)
	}

	var affCnt, lpCnt int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM user_affective_memories WHERE user_id = $1`, userID).Scan(&affCnt)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM user_lifepool_cooldowns WHERE user_id = $1`, userID).Scan(&lpCnt)
	if affCnt != 0 || lpCnt != 0 {
		t.Fatalf("privacy erasure leaked rows: user_affective_memories=%d user_lifepool_cooldowns=%d", affCnt, lpCnt)
	}

	// Write barrier must reject subsequent writes for deleted user
	if _, err := affStore.Record(ctx, AffectiveMemory{
		UserID:  userID,
		Content: "should be blocked",
	}, 0.9); err == nil {
		t.Fatal("expected write barrier error after user deletion")
	}
}
