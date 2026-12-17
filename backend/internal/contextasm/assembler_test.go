package contextasm

import (
	"errors"
	"strings"
	"testing"
)

func sampleBlocks() []Block {
	return []Block{
		{Name: "persona", Role: "system", Content: "球球是数字球友。", Protected: true, Version: "v1.0"},
		{Name: "facts", Role: "system", Content: "比分 1-0，佩德里进球。", Protected: true},
		{Name: "relationship", Role: "system", Content: "关系阶段 familiar，边界：不聊工作。"},
		{Name: "memories", Role: "system", Content: strings.Repeat("共同瞬间：一起看过那场逆转。", 80)},
		{Name: "recent_turns", Role: "user", Content: strings.Repeat("用户：刚才那球怎么样？球球：太精彩了。", 80)},
		{Name: "content_policy", Role: "system", Content: "最多 2 句，不超过 80 字，禁止新增赛事实体。", Protected: true},
		{Name: "user_input", Role: "user", Content: "我刚才说错了？", Protected: true},
	}
}

func TestAssembleNormalIncludesAllBlocksDeterministically(t *testing.T) {
	provenance := Provenance{Version: "v1.0", Hash: "abc123", Source: "bundle"}
	first, err := Assemble(sampleBlocks(), Policy{TargetTokens: 5000, HardTokens: 8000}, provenance)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Assemble(sampleBlocks(), Policy{TargetTokens: 5000, HardTokens: 8000}, provenance)
	if err != nil {
		t.Fatal(err)
	}
	if first.Snapshot.Hash != second.Snapshot.Hash {
		t.Fatalf("snapshot hash is not deterministic: %q vs %q", first.Snapshot.Hash, second.Snapshot.Hash)
	}
	if len(first.Snapshot.Blocks) != len(sampleBlocks()) {
		t.Fatalf("block count = %d", len(first.Snapshot.Blocks))
	}
	if first.Snapshot.PromptBundle.Version != "v1.0" || first.Snapshot.PromptBundle.Hash != "abc123" {
		t.Fatalf("provenance missing: %+v", first.Snapshot.PromptBundle)
	}
	if !strings.Contains(first.SystemText, "[persona]") || !strings.Contains(first.UserText, "我刚才说错了？") {
		t.Fatalf("rendered text missing blocks: system=%q user=%q", first.SystemText, first.UserText)
	}
}

func TestAssembleTrimsNonProtectedBlocksFirstAndKeepsProtected(t *testing.T) {
	blocks := sampleBlocks()
	// Small enough to require trimming recent_turns and memories, but larger
	// than protected content alone.
	policy := Policy{TargetTokens: 220, HardTokens: 600}
	result, err := Assemble(blocks, policy, Provenance{})
	if err != nil {
		t.Fatalf("unexpected overflow: %v", err)
	}
	if !result.Snapshot.Trimmed {
		t.Fatal("expected trimming flag")
	}
	if result.Snapshot.TotalTokens > policy.TargetTokens && result.Snapshot.TotalTokens > protectedTokens(result.Blocks) {
		// It is acceptable to remain above target only if protected blocks alone
		// exceed target; otherwise the loop should have trimmed non-protected blocks.
		t.Fatalf("non-protected content remained over target: total=%d target=%d", result.Snapshot.TotalTokens, policy.TargetTokens)
	}
	byName := map[string]Block{}
	for _, block := range result.Blocks {
		byName[block.Name] = block
	}
	for _, name := range []string{"persona", "facts", "content_policy", "user_input"} {
		if byName[name].Content == "" {
			t.Fatalf("protected block %q was emptied", name)
		}
	}
	if len(byName["recent_turns"].Content) >= len(blocks[4].Content) {
		t.Fatalf("recent_turns should be trimmed first: %d vs %d", len(byName["recent_turns"].Content), len(blocks[4].Content))
	}
	if len(byName["memories"].Content) >= len(blocks[3].Content) {
		t.Fatalf("memories should be trimmed after recent_turns: %d vs %d", len(byName["memories"].Content), len(blocks[3].Content))
	}
}

func TestAssembleHardOverflowFailsClosed(t *testing.T) {
	blocks := []Block{
		{Name: "facts", Role: "system", Content: strings.Repeat("事实锚点", 200), Protected: true},
		{Name: "recent_turns", Role: "user", Content: strings.Repeat("近期对话", 200)},
	}
	_, err := Assemble(blocks, Policy{TargetTokens: 100, HardTokens: 200}, Provenance{})
	if !errors.Is(err, ErrContextOverflow) {
		t.Fatalf("expected ErrContextOverflow, got %v", err)
	}
}

func TestProtectedBlocksSurviveTargetOverflowWithinHardCap(t *testing.T) {
	blocks := []Block{
		{Name: "facts", Role: "system", Content: strings.Repeat("事实", 100), Protected: true},
		{Name: "recent_turns", Role: "user", Content: strings.Repeat("旧对话", 100)},
	}
	result, err := Assemble(blocks, Policy{TargetTokens: 50, HardTokens: 1000}, Provenance{})
	if err != nil {
		t.Fatalf("protected content within hard cap should not fail: %v", err)
	}
	if result.Blocks[0].Content == "" {
		t.Fatal("protected facts were trimmed")
	}
	if !result.Snapshot.Blocks[0].Protected {
		t.Fatal("snapshot lost protected marker")
	}
}

func TestEstimateTokensHandlesChineseAndEnglish(t *testing.T) {
	if got := EstimateTokens("你好世界"); got != 6 {
		t.Fatalf("CJK estimate = %d, want 6", got)
	}
	if got := EstimateTokens("abcd"); got != 1 {
		t.Fatalf("ASCII estimate = %d, want 1", got)
	}
	if got := EstimateTokens(""); got != 0 {
		t.Fatalf("empty estimate = %d", got)
	}
}

func protectedTokens(blocks []Block) int {
	total := 0
	for _, block := range blocks {
		if block.Protected {
			total += EstimateTokens(block.Content)
		}
	}
	return total
}
