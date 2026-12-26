package companion

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/llm"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/memory"
	"qiuqiu/internal/relationship"
)

type stubPersonaLoader struct {
	text  string
	calls int
}

func (s *stubPersonaLoader) LoadPublishedPersona(context.Context) (string, error) {
	s.calls++
	return s.text, nil
}

type stubAffectiveSource struct {
	items   []memory.AffectiveMemory
	revived []string
	recorded []memory.AffectiveMemory
}

func (s *stubAffectiveSource) ActiveForUser(_ context.Context, _ string, proactiveOnly bool, limit int, _ time.Time) ([]memory.AffectiveMemory, error) {
	var out []memory.AffectiveMemory
	for _, m := range s.items {
		if proactiveOnly && !m.ProactiveAllowed {
			continue
		}
		out = append(out, m)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (s *stubAffectiveSource) ReviveByTopic(_ context.Context, _ string, topicKeyword string, _ time.Time) (int, error) {
	s.revived = append(s.revived, topicKeyword)
	return 1, nil
}

func (s *stubAffectiveSource) Record(_ context.Context, m memory.AffectiveMemory, _ float64) (int64, error) {
	s.recorded = append(s.recorded, m)
	return int64(len(s.recorded)), nil
}

func TestRuntimeContextProviderPersonaCacheAndInvalidation(t *testing.T) {
	loader := &stubPersonaLoader{text: "- 口癖规则：多聊战术细节"}
	provider := NewRuntimeContextProvider(loader, nil, nil)

	first := provider.StaticSystemPrefix(context.Background(), "基础人设")
	if !strings.Contains(first, "多聊战术细节") || !strings.Contains(first, "外部内容安全纪律") {
		t.Fatalf("expected persona + external discipline in prefix, got %q", first)
	}
	// 缓存命中不重复查库
	_ = provider.StaticSystemPrefix(context.Background(), "基础人设")
	if loader.calls != 1 {
		t.Fatalf("expected cached persona load count=1, got %d", loader.calls)
	}
	// 发布新版本后主动失效，下一回合立即生效
	loader.text = "- 口癖规则：新版本偏爱犀利复盘"
	provider.InvalidatePersonaCache()
	second := provider.StaticSystemPrefix(context.Background(), "基础人设")
	if !strings.Contains(second, "新版本偏爱犀利复盘") || loader.calls != 2 {
		t.Fatalf("expected invalidated persona to reload immediately, calls=%d got=%q", loader.calls, second)
	}
}

func TestRuntimeContextProviderDynamicGuardsInPlayAndProactive(t *testing.T) {
	affective := &stubAffectiveSource{
		items: []memory.AffectiveMemory{
			{Topic: "私密低谷", Content: "刚丢了工作很难受", WarmthTier: 4, ProactiveAllowed: false},
			{Topic: "主队偏好", Content: "铁杆利物浦球迷", WarmthTier: 2, ProactiveAllowed: true},
		},
	}
	lifePool := relationship.NewLifePoolService(nil)
	provider := NewRuntimeContextProvider(nil, affective, lifePool)
	now := time.Date(2026, 12, 26, 20, 0, 0, 0, time.UTC)

	// 1. 日常 lounge 非赛中回合：应包含全部活跃情感记忆 + 1 条生活池片段（<=65 字）
	loungeDyn := provider.BuildDynamicContext(context.Background(), DynamicContextRequest{
		UserID: "u-1", MatchID: matchstate.LoungeMatchID, InPlay: false, Proactive: false, Now: now,
	})
	if !strings.Contains(loungeDyn.AffectiveBlock, "利物浦") || !strings.Contains(loungeDyn.AffectiveBlock, "私密低谷") {
		t.Fatalf("expected user-initiated turn to see active memories, got %q", loungeDyn.AffectiveBlock)
	}
	if loungeDyn.LifePoolBlock == "" || len([]rune(loungeDyn.LifePoolBlock)) > relationship.LifePoolMaxRunes {
		t.Fatalf("expected bounded life pool item for lounge turn, got %q", loungeDyn.LifePoolBlock)
	}

	// 2. 赛中进行中：严格禁止注入生活池
	inPlayDyn := provider.BuildDynamicContext(context.Background(), DynamicContextRequest{
		UserID: "u-1", MatchID: "m-live", InPlay: true, Proactive: false, Now: now,
	})
	if inPlayDyn.LifePoolBlock != "" {
		t.Fatalf("expected empty life pool during in-play match, got %q", inPlayDyn.LifePoolBlock)
	}

	// 3. 主动回合：严格屏蔽 T4（proactive_allowed=false），且不注入生活池
	proactiveDyn := provider.BuildDynamicContext(context.Background(), DynamicContextRequest{
		UserID: "u-1", MatchID: "m-pre", InPlay: false, Proactive: true, Now: now,
	})
	if strings.Contains(proactiveDyn.AffectiveBlock, "私密低谷") {
		t.Fatalf("proactive turn must exclude T4 non-proactive memory, got %q", proactiveDyn.AffectiveBlock)
	}
	if !strings.Contains(proactiveDyn.AffectiveBlock, "利物浦") {
		t.Fatalf("proactive turn should retain T2 proactive-allowed memory, got %q", proactiveDyn.AffectiveBlock)
	}
	if proactiveDyn.LifePoolBlock != "" {
		t.Fatalf("proactive turn must not inject life pool, got %q", proactiveDyn.LifePoolBlock)
	}
}

func TestRuntimeContextObserveUserTurnAndRealizerSanitizesToolCall(t *testing.T) {
	affective := &stubAffectiveSource{}
	loader := &stubPersonaLoader{text: "- 人格签名：懂球真球友"}
	provider := NewRuntimeContextProvider(loader, affective, relationship.NewLifePoolService(nil))

	provider.ObserveUserTurn(context.Background(), "u-fan", IntentPersonalShare, "我是铁杆阿森纳球迷，最喜欢萨卡", time.Now())
	if len(affective.revived) == 0 || len(affective.recorded) != 1 || affective.recorded[0].Category != "preference" {
		t.Fatalf("expected topic revival + preference recording, revived=%v recorded=%+v", affective.revived, affective.recorded)
	}

	var capturedSystem, capturedUser string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []llm.Message `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Messages) >= 2 {
			capturedSystem = body.Messages[0].Content
			capturedUser = body.Messages[1].Content
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"<tool_call>{\"name\":\"leak\"}</tool_call>这球真漂亮！"}}]}`))
	}))
	defer server.Close()

	realizer := NewLLMReplyRealizer(llm.NewClient(server.URL, "k", "m")).WithRuntimeContext(provider)
	out, err := realizer.Realize(context.Background(), RealizationRequest{
		UserInput:        "萨卡状态怎么样",
		Intent:           IntentSmalltalk,
		ReliableText:     "这球真漂亮。",
		AffectiveContext: "[主队偏好] 铁杆阿森纳球迷",
		LifePoolContext:  "昨晚补完英超集锦。",
		Decision: relationship.Decision{
			Speech: &relationship.SpeechPlan{Content: relationship.ContentPolicy{MaxSentences: 2, MaxCharacters: 60}},
		},
	})
	if err != nil {
		t.Fatalf("realize failed: %v", err)
	}
	if out.Text != "这球真漂亮！" {
		t.Fatalf("expected <tool_call> stripped, got %q", out.Text)
	}
	if !strings.Contains(capturedSystem, "懂球真球友") || !strings.Contains(capturedSystem, "外部内容安全纪律") {
		t.Fatalf("expected persona + discipline in realizer system prompt, got %q", capturedSystem)
	}
	if !strings.Contains(capturedUser, "铁杆阿森纳球迷") || !strings.Contains(capturedUser, "英超集锦") {
		t.Fatalf("expected affective + life pool injected in user prompt, got %q", capturedUser)
	}
}
