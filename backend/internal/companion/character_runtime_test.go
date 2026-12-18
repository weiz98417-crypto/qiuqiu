package companion

import (
	"context"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/contextasm"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/relationship"
)

func TestRealizerContextIncludesAffectRelationshipAndPolicyFields(t *testing.T) {
	realizer := &LLMReplyRealizer{systemPrompt: "你是球球的语言实现层。", promptVersion: "v1.1", promptSource: "bundle"}
	decision := relationship.Decision{
		Relationship: relationship.RelationshipView{Stage: relationship.StageFirstMeeting},
		Actions:      []relationship.CommunicationAct{relationship.ActDisagree, relationship.ActOpinion},
		Presentation: relationship.PresentationPlan{Affect: relationship.AffectState{
			Valence: 0.4, Arousal: 0.8, Tension: 0.7, Confidence: 0.3, Engagement: 0.6,
		}},
		Speech: &relationship.SpeechPlan{Content: relationship.ContentPolicy{
			Goal: "disagree+opinion", MaxSentences: 2, MaxCharacters: 80,
			Tone: "reserved", Stance: "reserve", HedgeLevel: "mild",
		}},
	}
	messages, snapshot, err := realizer.buildMessages(RealizationRequest{
		UserInput:    "他今天踢得明明挺好",
		Intent:       IntentSmalltalk,
		Decision:     decision,
		ReliableText: "我不太这么看，这点我保留。",
	})
	if err != nil {
		t.Fatalf("buildMessages: %v", err)
	}
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(messages))
	}
	userText := messages[1].Content
	for _, want := range []string{"当前情绪状态", "紧张度偏高", "first_meeting", "客气", "语气：reserved", "立场：reserve", "保留程度：mild", "保留独立判断", "允许的调侃范围", "用户边界摘要"} {
		if !strings.Contains(userText, want) {
			t.Fatalf("user context missing %q:\n%s", want, userText)
		}
	}
	if strings.Contains(userText, "0.8") || strings.Contains(userText, "0.7") {
		t.Fatalf("affect block leaked raw numeric values:\n%s", userText)
	}
	blockNames := map[string]bool{}
	blockProtected := map[string]bool{}
	for _, block := range snapshot.Blocks {
		blockNames[block.Name] = true
		blockProtected[block.Name] = block.Protected
	}
	if !blockNames["affect"] || !blockNames["relationship"] || !blockNames["content_policy"] {
		t.Fatalf("snapshot blocks missing: %+v", snapshot.Blocks)
	}
	if blockProtected["affect"] || blockProtected["relationship"] || !blockProtected["content_policy"] || !blockProtected["facts"] {
		t.Fatalf("unexpected protected flags: %+v", snapshot.Blocks)
	}
}

func TestRealizerContextTrimsAffectBeforeProtectedBlocks(t *testing.T) {
	realizer := &LLMReplyRealizer{
		systemPrompt:  "你是球球的语言实现层。",
		promptVersion: "v1.1",
		contextPolicy: contextasm.Policy{TargetTokens: 1, HardTokens: 5000},
	}
	decision := relationship.Decision{
		Relationship: relationship.RelationshipView{Stage: relationship.StageWatchBuddy, BoundaryCount: 1},
		Actions:      []relationship.CommunicationAct{relationship.ActAcknowledge},
		Presentation: relationship.PresentationPlan{Affect: relationship.AffectState{
			Valence: 0.4, Arousal: 0.8, Tension: 0.7, Confidence: 0.3, Engagement: 0.6,
		}},
		Speech: &relationship.SpeechPlan{Content: relationship.ContentPolicy{
			Goal: "ack", MaxSentences: 2, MaxCharacters: 80, Tone: "reserved", Stance: "reserve", HedgeLevel: "mild",
			ForbiddenTopics: []string{"工作细节"},
		}},
	}
	_, snapshot, err := realizer.buildMessages(RealizationRequest{
		UserInput: "他今天踢得明明挺好", Intent: IntentSmalltalk, Decision: decision, ReliableText: "我不太这么看。",
	})
	if err != nil {
		t.Fatalf("buildMessages: %v", err)
	}
	if !snapshot.Trimmed || snapshot.Hash == "" {
		t.Fatalf("snapshot = %+v, want trimmed and hashed", snapshot)
	}
	blocks := map[string]contextasm.SnapshotBlock{}
	for _, block := range snapshot.Blocks {
		blocks[block.Name] = block
	}
	if !blocks["affect"].Truncated || blocks["affect"].Protected {
		t.Fatalf("affect block = %+v, want trimmed non-protected", blocks["affect"])
	}
	if blocks["facts"].Truncated || !blocks["facts"].Protected || blocks["content_policy"].Truncated || !blocks["content_policy"].Protected {
		t.Fatalf("protected blocks changed: facts=%+v content_policy=%+v", blocks["facts"], blocks["content_policy"])
	}
}

func TestReserveStanceRejectsSycophanticRealization(t *testing.T) {
	decision := relationship.Decision{
		Speech: &relationship.SpeechPlan{Content: relationship.ContentPolicy{
			MaxSentences: 2, MaxCharacters: 80, Stance: "reserve",
		}},
	}
	err := validateRealizedText("你说得对，完全同意。", "", decision)
	if err == nil || ruleID(err) != "forbidden_sycophancy" {
		t.Fatalf("err = %v (rule %q), want forbidden_sycophancy", err, ruleID(err))
	}
	if err := validateRealizedText("我不这么看，这点我保留。", "", decision); err != nil {
		t.Fatalf("reserved opinion rejected: %v", err)
	}
	independent := decision
	independent.Speech = &relationship.SpeechPlan{Content: relationship.ContentPolicy{
		MaxSentences: 2, MaxCharacters: 80, Stance: "independent",
	}}
	if err := validateRealizedText("你说得对，完全同意。", "", independent); err != nil {
		t.Fatalf("independent stance should not trigger sycophancy rule: %v", err)
	}
}

func TestAgentFallsBackWhenRealizerCapitulatesInReserveStance(t *testing.T) {
	agent := NewAgent(NewStoreMemoryTools(matchstate.NewStore())).
		WithDirector(relationship.NewDirector(relationship.NewMemoryRepository())).
		WithRealizer(fakeRealizer{text: "你说得对，完全同意。"}, time.Second)
	response, err := agent.HandleMessage(context.Background(), MessageRequest{
		SignalID: "reserve-sycophancy-1",
		MatchID:  "match-1",
		UserID:   "user-1",
		Text:     "在吗？这人就是个废物",
		Now:      time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("HandleMessage: %v", err)
	}
	if response.Reply == "你说得对，完全同意。" || strings.TrimSpace(response.Reply) == "" {
		t.Fatalf("sycophantic reply accepted: %q", response.Reply)
	}
	if response.Trace.Reason != "realize_fallback_policy" {
		t.Fatalf("trace reason = %q, want realize_fallback_policy", response.Trace.Reason)
	}
	if response.Trace.RelationshipDecision == nil || response.Trace.RelationshipDecision.Speech == nil ||
		response.Trace.RelationshipDecision.Speech.Content.Stance != "reserve" {
		t.Fatalf("decision policy = %+v", response.Trace.RelationshipDecision)
	}
	foundRule := false
	for _, call := range response.Trace.ToolCalls {
		if call.Args["rule"] == "forbidden_sycophancy" {
			foundRule = true
		}
	}
	if !foundRule {
		t.Fatalf("trace tool calls missing forbidden_sycophancy rule: %+v", response.Trace.ToolCalls)
	}
}

func TestDefaultRealizerPromptCarriesStableStanceAndBoundaries(t *testing.T) {
	for _, want := range []string{"稳定人格与立场", "不因用户施压就无条件改口", "你说得对", "first_meeting", "禁止恋爱化"} {
		if !strings.Contains(DefaultRealizerSystemPrompt, want) {
			t.Fatalf("default prompt missing %q", want)
		}
	}
}
