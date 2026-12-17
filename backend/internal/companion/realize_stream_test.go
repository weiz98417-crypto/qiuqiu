package companion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/llm"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/relationship"
)

type fakeStreamingRealizer struct {
	chunks         []string
	err            error
	wholeCalls     int
	streamCalls    int
	lastRequest    RealizationRequest
	wholeReplyText string
}

func (fake *fakeStreamingRealizer) Realize(_ context.Context, req RealizationRequest) (RealizedTurn, error) {
	fake.wholeCalls++
	fake.lastRequest = req
	text := fake.wholeReplyText
	if text == "" {
		text = strings.Join(fake.chunks, "")
	}
	return RealizedTurn{Text: strings.TrimSpace(text), ModelCall: &ModelCallTrace{Role: "realizer"}}, fake.err
}

func (fake *fakeStreamingRealizer) RealizeStream(_ context.Context, req RealizationRequest, emit func(string) error) (RealizedTurn, error) {
	fake.streamCalls++
	fake.lastRequest = req
	var text strings.Builder
	for _, chunk := range fake.chunks {
		text.WriteString(chunk)
		if err := emit(chunk); err != nil {
			return RealizedTurn{ModelCall: &ModelCallTrace{Role: "realizer", Error: err.Error()}}, err
		}
	}
	if fake.err != nil {
		return RealizedTurn{ModelCall: &ModelCallTrace{Role: "realizer", Error: fake.err.Error()}}, fake.err
	}
	return RealizedTurn{Text: strings.TrimSpace(text.String()), ModelCall: &ModelCallTrace{Role: "realizer"}}, nil
}

type collectedStream struct {
	sentences     []StreamedSentence
	finals        []StreamedFinal
	sentenceCalls int
}

func (collected *collectedStream) hooks() *ReplyStreamHooks {
	return &ReplyStreamHooks{
		OnSentence: func(_ context.Context, sentence StreamedSentence) error {
			collected.sentenceCalls++
			collected.sentences = append(collected.sentences, sentence)
			return nil
		},
		OnFinal: func(_ context.Context, final StreamedFinal) error {
			collected.finals = append(collected.finals, final)
			return nil
		},
	}
}

func streamingTestAgent(realizer ReplyRealizer) *Agent {
	return NewAgent(NewStoreMemoryTools(matchstate.NewStore())).
		WithDirector(relationship.NewDirector(relationship.NewMemoryRepository())).
		WithRealizer(realizer, time.Second)
}

func streamingTestRequest(signalID, text string, hooks *ReplyStreamHooks) MessageRequest {
	return MessageRequest{
		SignalID: signalID, MatchID: "match-1", UserID: "user-1", Text: text,
		Now:    time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC),
		Stream: hooks,
	}
}

func TestAgentStreamingRealizerReleasesValidatedSentencesAndFinalRevision(t *testing.T) {
	realizer := &fakeStreamingRealizer{chunks: []string{"嗯，", "接着看。", "这球", "真漂亮。"}}
	collected := &collectedStream{}
	agent := streamingTestAgent(realizer)
	response, err := agent.HandleMessage(context.Background(), streamingTestRequest("stream-ok-1", "在吗", collected.hooks()))
	if err != nil {
		t.Fatalf("HandleMessage: %v", err)
	}
	if response.Reply != "嗯，接着看。这球真漂亮。" {
		t.Fatalf("reply = %q", response.Reply)
	}
	if realizer.streamCalls != 1 || realizer.wholeCalls != 0 {
		t.Fatalf("streamCalls=%d wholeCalls=%d", realizer.streamCalls, realizer.wholeCalls)
	}
	if realizer.lastRequest.Grounding.FactMode != relationship.FactModeNone || len(realizer.lastRequest.Grounding.RequiredAnchors) != 0 {
		t.Fatalf("streaming request grounding = %+v", realizer.lastRequest.Grounding)
	}
	if len(collected.sentences) != 2 || collected.sentences[0].Text != "嗯，接着看。" || collected.sentences[1].Text != "这球真漂亮。" {
		t.Fatalf("sentences = %+v", collected.sentences)
	}
	if collected.sentences[0].Revision != 1 || collected.sentences[1].Revision != 2 || collected.sentences[1].Cumulative != "嗯，接着看。这球真漂亮。" {
		t.Fatalf("sentence revisions = %+v", collected.sentences)
	}
	if len(collected.finals) != 1 || collected.finals[0].Text != "嗯，接着看。这球真漂亮。" || collected.finals[0].Revision != 3 || collected.finals[0].Fallback {
		t.Fatalf("final = %+v", collected.finals)
	}
	if response.Trace.Reason != "relationship_plan_realized" {
		t.Fatalf("trace reason = %q", response.Trace.Reason)
	}
}

func TestAgentStreamingUsesHTTPLLMRealizer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request llm.ChatRequest
		_ = json.NewDecoder(r.Body).Decode(&request)
		if !request.Stream {
			t.Errorf("expected streaming request")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, token := range []string{"行，", "陪你看着。"} {
			payload, _ := json.Marshal(map[string]interface{}{
				"choices": []map[string]interface{}{{"delta": map[string]string{"content": token}}},
			})
			fmt.Fprintf(w, "data: %s\n\n", payload)
		}
		fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":40,\"completion_tokens\":8,\"total_tokens\":48}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	realizer := NewLLMReplyRealizer(llm.NewClient(server.URL, "test-key", "test-model"))
	collected := &collectedStream{}
	agent := streamingTestAgent(realizer)
	response, err := agent.HandleMessage(context.Background(), streamingTestRequest("stream-http-1", "在吗", collected.hooks()))
	if err != nil {
		t.Fatalf("HandleMessage: %v", err)
	}
	if response.Reply != "行，陪你看着。" || len(collected.sentences) != 1 {
		t.Fatalf("reply=%q sentences=%+v", response.Reply, collected.sentences)
	}
	if len(response.Trace.ModelCalls) != 1 {
		t.Fatalf("model calls = %+v", response.Trace.ModelCalls)
	}
	call := response.Trace.ModelCalls[0]
	if call.Role != "realizer" || call.Model != "test-model" || call.PromptTokens != 40 || call.CompletionTokens != 8 || call.TotalTokens != 48 || call.UsageMissing {
		t.Fatalf("model call = %+v", call)
	}
	if len(collected.finals) != 1 || collected.finals[0].Revision != 2 {
		t.Fatalf("final = %+v", collected.finals)
	}
}

func TestAgentStreamingBlocksForbiddenSentenceBeforeRelease(t *testing.T) {
	realizer := &fakeStreamingRealizer{chunks: []string{"主人，", "接着看。"}}
	collected := &collectedStream{}
	agent := streamingTestAgent(realizer)
	response, err := agent.HandleMessage(context.Background(), streamingTestRequest("stream-before-1", "在吗", collected.hooks()))
	if err != nil {
		t.Fatalf("HandleMessage: %v", err)
	}
	if response.Reply == "主人，接着看。" || response.Reply == "" {
		t.Fatalf("unsafe reply leaked: %q", response.Reply)
	}
	if len(collected.sentences) != 0 || len(collected.finals) != 0 {
		t.Fatalf("unsafe sentence was released: sentences=%+v finals=%+v", collected.sentences, collected.finals)
	}
	if response.Trace.Reason != "realize_fallback_policy" {
		t.Fatalf("trace reason = %q", response.Trace.Reason)
	}
	args := toolCallArgs(response.Trace, "realize.stream_validation")
	if args["rule"] != "forbidden_relationship_addressing" || args["result"] != "fallback_before_release" || args["sentenceIndex"] != "0" {
		t.Fatalf("stream validation args = %+v", args)
	}
}

func TestAgentStreamingLateValidationFailureSendsFallbackFinalRevision(t *testing.T) {
	realizer := &fakeStreamingRealizer{chunks: []string{"嗯，接着看。", "主人，我在。"}}
	collected := &collectedStream{}
	agent := streamingTestAgent(realizer)
	response, err := agent.HandleMessage(context.Background(), streamingTestRequest("stream-after-1", "在吗", collected.hooks()))
	if err != nil {
		t.Fatalf("HandleMessage: %v", err)
	}
	if response.Reply == "嗯，接着看。主人，我在。" || response.Reply == "" {
		t.Fatalf("unsafe second sentence leaked: %q", response.Reply)
	}
	if len(collected.sentences) != 1 || collected.sentences[0].Text != "嗯，接着看。" {
		t.Fatalf("sentences = %+v", collected.sentences)
	}
	if len(collected.finals) != 1 || !collected.finals[0].Fallback || collected.finals[0].Text != response.Reply {
		t.Fatalf("finals = %+v reply=%q", collected.finals, response.Reply)
	}
	if collected.finals[0].Rule != "forbidden_relationship_addressing" || collected.finals[0].FailedSentenceIndex != 1 || collected.finals[0].Revision != 2 {
		t.Fatalf("final failure metadata = %+v", collected.finals[0])
	}
	if response.Trace.Reason != "realize_stream_fallback_after_release" {
		t.Fatalf("trace reason = %q", response.Trace.Reason)
	}
	args := toolCallArgs(response.Trace, "realize.stream_validation")
	if args["rule"] != "forbidden_relationship_addressing" || args["sentenceIndex"] != "1" || args["result"] != "fallback_after_release" {
		t.Fatalf("stream validation args = %+v", args)
	}
}

func TestAgentStreamingCumulativeCharacterLimitFallsBackAfterRelease(t *testing.T) {
	long := strings.Repeat("嗯", 90) + "。"
	realizer := &fakeStreamingRealizer{chunks: []string{"嗯，接着看。", long}}
	collected := &collectedStream{}
	agent := streamingTestAgent(realizer)
	response, err := agent.HandleMessage(context.Background(), streamingTestRequest("stream-limit-1", "在吗", collected.hooks()))
	if err != nil {
		t.Fatalf("HandleMessage: %v", err)
	}
	if len(collected.sentences) != 1 || len(collected.finals) != 1 || !collected.finals[0].Fallback {
		t.Fatalf("sentences=%+v finals=%+v", collected.sentences, collected.finals)
	}
	args := toolCallArgs(response.Trace, "realize.stream_validation")
	if args["rule"] != "max_characters" && args["rule"] != "max_sentences" {
		t.Fatalf("rule = %q, want cumulative limit", args["rule"])
	}
	if response.Reply == "" {
		t.Fatal("missing fallback reply")
	}
}

func TestAgentStreamingUpstreamInterruptionFallsBack(t *testing.T) {
	t.Run("before release", func(t *testing.T) {
		realizer := &fakeStreamingRealizer{chunks: []string{"行，"}, err: errors.New("upstream disconnect")}
		collected := &collectedStream{}
		agent := streamingTestAgent(realizer)
		response, err := agent.HandleMessage(context.Background(), streamingTestRequest("stream-break-1", "在吗", collected.hooks()))
		if err != nil {
			t.Fatalf("HandleMessage: %v", err)
		}
		if len(collected.sentences) != 0 || len(collected.finals) != 0 {
			t.Fatalf("partial output released: sentences=%+v finals=%+v", collected.sentences, collected.finals)
		}
		if response.Trace.Reason != "realize_fallback_error" || response.Reply == "" {
			t.Fatalf("trace reason = %q reply=%q", response.Trace.Reason, response.Reply)
		}
		args := toolCallArgs(response.Trace, "realize.stream_validation")
		if args["rule"] != "upstream_error" || args["result"] != "fallback_before_release" {
			t.Fatalf("args = %+v", args)
		}
	})
	t.Run("after release", func(t *testing.T) {
		realizer := &fakeStreamingRealizer{chunks: []string{"嗯，接着看。"}, err: errors.New("upstream disconnect")}
		collected := &collectedStream{}
		agent := streamingTestAgent(realizer)
		response, err := agent.HandleMessage(context.Background(), streamingTestRequest("stream-break-2", "在吗", collected.hooks()))
		if err != nil {
			t.Fatalf("HandleMessage: %v", err)
		}
		if len(collected.sentences) != 1 || len(collected.finals) != 1 || !collected.finals[0].Fallback {
			t.Fatalf("sentences=%+v finals=%+v", collected.sentences, collected.finals)
		}
		if response.Trace.Reason != "realize_stream_fallback_after_release" {
			t.Fatalf("trace reason = %q", response.Trace.Reason)
		}
		args := toolCallArgs(response.Trace, "realize.stream_validation")
		if args["rule"] != "upstream_error" || args["result"] != "fallback_after_release" {
			t.Fatalf("args = %+v", args)
		}
	})
}

func TestAgentAnchoredAndFactTurnsNeverUseUnvalidatedStreaming(t *testing.T) {
	makeDecision := func() relationship.Decision {
		return relationship.Decision{
			ID: "decision-1",
			Speech: &relationship.SpeechPlan{Content: relationship.ContentPolicy{
				MaxSentences: 2, MaxCharacters: 80,
				RequiredAnchors: []string{"萨拉赫"},
			}},
		}
	}
	t.Run("anchors keep whole realization", func(t *testing.T) {
		realizer := &fakeStreamingRealizer{
			chunks:         []string{"主人，这球真漂亮。"},
			wholeReplyText: "萨拉赫禁区内推射破门，真漂亮。",
		}
		collected := &collectedStream{}
		agent := NewAgent(NewStoreMemoryTools(matchstate.NewStore())).WithRealizer(realizer, time.Second)
		trace := Trace{ID: "trace-anchored"}
		reply := agent.realizeReply(context.Background(), AgentBoundaryRequest{
			Text: "刚刚那个球真漂亮吧", Stream: collected.hooks(),
		}, IntentEmotionReaction, "萨拉赫禁区内推射破门，真漂亮。", []string{"萨拉赫"}, makeDecision(), &trace)
		if realizer.streamCalls != 0 || realizer.wholeCalls != 1 {
			t.Fatalf("anchored turn streamCalls=%d wholeCalls=%d", realizer.streamCalls, realizer.wholeCalls)
		}
		if len(collected.sentences) != 0 || len(collected.finals) != 0 {
			t.Fatalf("anchored turn streamed sentences: %+v finals=%+v", collected.sentences, collected.finals)
		}
		if realizer.lastRequest.Grounding.FactMode != relationship.FactModeAnchored || len(realizer.lastRequest.Grounding.RequiredAnchors) == 0 {
			t.Fatalf("anchored grounding = %+v", realizer.lastRequest.Grounding)
		}
		if !strings.Contains(reply, "萨拉赫禁区内推射破门") {
			t.Fatalf("anchored reply = %q", reply)
		}
	})
	t.Run("claim fact mode keeps whole realization", func(t *testing.T) {
		realizer := &fakeStreamingRealizer{
			chunks:         []string{"主人，这球真漂亮。"},
			wholeReplyText: "这球确实漂亮。",
		}
		collected := &collectedStream{}
		agent := NewAgent(NewStoreMemoryTools(matchstate.NewStore())).WithRealizer(realizer, time.Second)
		trace := Trace{ID: "trace-claim", Claim: &FactClaim{Kind: "event_reference", Status: ClaimStatusConfirmed}}
		decision := relationship.Decision{Speech: &relationship.SpeechPlan{Content: relationship.ContentPolicy{MaxSentences: 2, MaxCharacters: 80}}}
		_ = agent.realizeReply(context.Background(), AgentBoundaryRequest{
			Text: "刚刚那个球真漂亮吧", Stream: collected.hooks(),
		}, IntentEmotionReaction, "这球确实漂亮。", nil, decision, &trace)
		if realizer.streamCalls != 0 || realizer.wholeCalls != 1 || len(collected.sentences) != 0 {
			t.Fatalf("claimed fact turn streamCalls=%d wholeCalls=%d sentences=%+v", realizer.streamCalls, realizer.wholeCalls, collected.sentences)
		}
		if realizer.lastRequest.Grounding.FactMode != relationship.FactModeDeterministic {
			t.Fatalf("claim grounding = %+v", realizer.lastRequest.Grounding)
		}
	})
	t.Run("fact intent bypasses realizer entirely", func(t *testing.T) {
		realizer := &fakeStreamingRealizer{chunks: []string{"主队已经3比0了。"}}
		collected := &collectedStream{}
		agent := NewAgent(NewStoreMemoryTools(matchstate.NewStore())).
			WithDirector(relationship.NewDirector(relationship.NewMemoryRepository())).
			WithRealizer(realizer, time.Second)
		fact, err := agent.HandleMessage(context.Background(), MessageRequest{
			SignalID: "fact-1", MatchID: "match-1", UserID: "user-1", Text: "现在几比几？",
			Now:    time.Date(2026, 7, 17, 6, 32, 0, 0, time.UTC),
			Stream: collected.hooks(),
		})
		if err != nil {
			t.Fatalf("fact HandleMessage: %v", err)
		}
		if realizer.streamCalls != 0 || realizer.wholeCalls != 0 {
			t.Fatalf("fact intent reached realizer: stream=%d whole=%d", realizer.streamCalls, realizer.wholeCalls)
		}
		if len(collected.sentences) != 0 || fact.Trace.Reason != "deterministic_fact_policy" {
			t.Fatalf("fact turn reason=%q sentences=%+v", fact.Trace.Reason, collected.sentences)
		}
	})
}

func TestRealizedValidatorRuleMatrix(t *testing.T) {
	decision := relationship.Decision{Speech: &relationship.SpeechPlan{Content: relationship.ContentPolicy{
		MaxSentences: 2, MaxCharacters: 30, QuestionAllowed: false,
		ForbiddenClaims:    []string{"new_score", "new_player", "new_event"},
		ForbiddenTopics:    []string{"工作细节"},
		RecentPhraseHashes: []uint64{phraseHash("在，看着呢。")},
	}}}
	tests := []struct {
		name          string
		input         string
		text          string
		allowedSource string
		wantRule      string
	}{
		{name: "sentence forbidden language", text: "我在后台看着呢。", wantRule: "forbidden_language"},
		{name: "sentence forbidden topic", text: "工作细节先不聊。", wantRule: "forbidden_topic"},
		{name: "sentence banter", text: "又毒奶了吧。", wantRule: "banter_without_permission"},
		{name: "sentence addressing", text: "老伙计来了。", wantRule: "unpermitted_addressing"},
		{name: "sentence relationship addressing", text: "老婆来了。", wantRule: "forbidden_relationship_addressing"},
		{name: "sentence insult", text: "这人就是个废物。", wantRule: "personal_insult"},
		{name: "sentence directed profanity", text: "他妈的又来了。", wantRule: "directed_profanity"},
		{name: "sentence profanity level", text: "卧槽真快。", wantRule: "profanity_level"},
		{name: "sentence unplanned question", text: "你在看吗？", wantRule: "question_not_allowed"},
		{name: "sentence forbidden match claim", text: "第78分钟努涅斯被换下。", wantRule: "forbidden_match_claim"},
		{name: "sentence new player", text: "萨拉赫这点我喜欢。", wantRule: "new_player"},
		{name: "sentence new player allowed from input", input: "我喜欢萨拉赫", text: "萨拉赫这点我喜欢。", allowedSource: "我喜欢萨拉赫"},
		{name: "cumulative characters", text: strings.Repeat("嗯", 31) + "。", wantRule: "max_characters"},
		{name: "cumulative sentences", text: "一。二。三。", wantRule: "max_sentences"},
		{name: "cumulative recent repeat", text: "在，看着呢。", wantRule: "recent_phrase_repeat"},
		{name: "presence only context", input: "继续", text: "我在。", wantRule: "presence_only"},
		{name: "disbelief context", input: "真的假的？", text: "没那回事。", wantRule: "disbelief_context"},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			validator := newRealizedValidator(testCase.input, IntentEmotionReaction, decision, testCase.allowedSource)
			err := validator.ValidateFinal(testCase.text)
			if testCase.wantRule == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || ruleID(err) != testCase.wantRule {
				t.Fatalf("error = %v rule=%q, want %q", err, ruleID(err), testCase.wantRule)
			}
		})
	}
	anchorsDecision := relationship.Decision{Speech: &relationship.SpeechPlan{Content: relationship.ContentPolicy{
		MaxSentences: 2, MaxCharacters: 60, RequiredAnchors: []string{"萨拉赫", "1-0"},
	}}}
	if err := newRealizedValidator("", IntentSmalltalk, anchorsDecision, "").ValidateCumulative("萨拉赫进球。"); err == nil || ruleID(err) != "required_anchors" {
		t.Fatalf("required anchors error = %v", err)
	}
	questionDecision := relationship.Decision{Speech: &relationship.SpeechPlan{Content: relationship.ContentPolicy{
		MaxSentences: 3, MaxCharacters: 60, QuestionAllowed: true,
	}}}
	if err := newRealizedValidator("", IntentSmalltalk, questionDecision, "").ValidateCumulative("看吗？好看吗？"); err == nil || ruleID(err) != "too_many_questions" {
		t.Fatalf("too many questions error = %v", err)
	}
	if err := newRealizedValidator("", IntentSmalltalk, questionDecision, "").ValidateCumulative("看吗？好看。"); err != nil {
		t.Fatalf("single allowed question rejected: %v", err)
	}
}

func TestExtractCompleteSentencesKeepsRemainder(t *testing.T) {
	sentences, remainder := extractCompleteSentences("第一句。第二句！！还在写")
	if len(sentences) != 2 || sentences[0] != "第一句。" || sentences[1] != "第二句！！" || remainder != "还在写" {
		t.Fatalf("sentences=%q remainder=%q", sentences, remainder)
	}
}

func toolCallArgs(trace Trace, name string) map[string]string {
	for _, call := range trace.ToolCalls {
		if call.Name == name {
			return call.Args
		}
	}
	return map[string]string{}
}
