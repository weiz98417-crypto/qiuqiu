package memory

import (
	"math"
	"testing"
	"time"
)

func TestAffectiveTierClampingAndProactiveGate(t *testing.T) {
	if got := ClampTierForSource(4, "inferred"); got != 1 {
		t.Fatalf("inferred tier = %d, want 1", got)
	}
	if got := ClampTierForSource(4, "user_confirmed"); got != 2 {
		t.Fatalf("user_confirmed tier = %d, want 2", got)
	}
	if got := ClampTierForSource(4, "user_explicit"); got != 4 {
		t.Fatalf("user_explicit tier = %d, want 4", got)
	}
	if ProactiveAllowedFor(0, "normal") {
		t.Fatal("T0 must not be proactive")
	}
	if ProactiveAllowedFor(4, "normal") {
		t.Fatal("T4 must not be proactive")
	}
	if ProactiveAllowedFor(3, "sensitive") {
		t.Fatal("sensitive T3 must not be proactive")
	}
	if !ProactiveAllowedFor(2, "normal") || !ProactiveAllowedFor(3, "normal") {
		t.Fatal("normal T2/T3 should allow proactive mention")
	}
}

func TestAffectiveHalfLifeDecayAndStabilityExempt(t *testing.T) {
	baseTime := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	// affective 半衰期 14 天：14 天后衰减到 0.5x，90 天后跌破沉底阈值 0.05
	aff := AffectiveMemory{
		MemoryKind:     "affective",
		Strength:       1.0,
		HalfLifeDays:   BaseHalfLife("affective"),
		LastRecalledAt: baseTime,
	}
	after14 := CurrentStrength(aff, baseTime.Add(14*24*time.Hour))
	if math.Abs(after14-0.5) > 0.01 {
		t.Fatalf("after 14d affective strength = %.4f, want ~0.5", after14)
	}
	after90 := CurrentStrength(aff, baseTime.Add(90*24*time.Hour))
	if after90 >= SinkThreshold {
		t.Fatalf("after 90d affective strength = %.4f, want < %.2f", after90, SinkThreshold)
	}
	if rev := RevivedStrength(after90); rev < ReviveMinStrength {
		t.Fatalf("revived strength = %.4f, want >= %.2f", rev, ReviveMinStrength)
	}

	// 用户显式偏好（主队/雷区）豁免衰减
	pref := AffectiveMemory{
		MemoryKind:      "semantic",
		Category:        "preference",
		Strength:        1.5,
		HalfLifeDays:    30,
		StabilityExempt: IsStabilityExempt("user_explicit", 0.95, "preference"),
		LastRecalledAt:  baseTime,
	}
	if !pref.StabilityExempt {
		t.Fatal("expected user_explicit high-confidence preference to be stability exempt")
	}
	if got := CurrentStrength(pref, baseTime.Add(365*24*time.Hour)); got != 1.5 {
		t.Fatalf("stability exempt memory decayed to %.4f", got)
	}
}
