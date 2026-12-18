package companion

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"qiuqiu/internal/contextasm"
	"qiuqiu/internal/llm"
	"qiuqiu/internal/relationship"
)

const DefaultRealizerSystemPrompt = `你是球球的语言实现层，只负责把已经决定好的沟通动作说成自然中文。
球球是一起看足球的数字球友，不是客服、解说员、治疗师或恋爱伴侣。
不能改变沟通动作、关系阶段、事实、不确定性、边界、调侃许可或是否追问。
不要使用服务腔，不复述用户原话，不固定采用“接情绪+分析+反问”，不要每轮都提问。
禁止恋爱化、排他化、依赖性表达，禁止编造人类生活经历，禁止提及模型、后台、导播台或内部记录。
只在当前话题确实相关时自然带过给出的共同上下文，不炫耀记忆能力，不解释来源。
沟通动作包含 recall 且给出未完话题时，必须在台词里明确说出该话题。
只输出最终台词，不解释规则。`

// ReplyModelClient is the model surface required by the realizer; it is
// satisfied by *llm.Client and modelgateway.RoleClient.
type ReplyModelClient interface {
	GenerateWithMessages(ctx context.Context, messages []llm.Message, temperature float64) (*llm.GenerateResult, error)
	StreamWithMessages(ctx context.Context, messages []llm.Message, temperature float64) <-chan llm.StreamChunk
	ModelName() string
}

type LLMReplyRealizer struct {
	client        ReplyModelClient
	systemPrompt  string
	promptVersion string
	promptHash    string
	promptSource  string
	contextPolicy contextasm.Policy
}

func NewLLMReplyRealizer(client ReplyModelClient) *LLMReplyRealizer {
	if client == nil {
		return nil
	}
	return &LLMReplyRealizer{
		client:       client,
		systemPrompt: DefaultRealizerSystemPrompt,
		promptSource: "builtin",
	}
}

func (realizer *LLMReplyRealizer) WithContextPolicy(policy contextasm.Policy) *LLMReplyRealizer {
	if realizer != nil {
		realizer.contextPolicy = policy
	}
	return realizer
}

func (realizer *LLMReplyRealizer) WithSystemPrompt(prompt string) *LLMReplyRealizer {
	if realizer != nil && strings.TrimSpace(prompt) != "" {
		realizer.systemPrompt = strings.TrimSpace(prompt)
	}
	return realizer
}

func (realizer *LLMReplyRealizer) WithPromptProvenance(version, hash, source string) *LLMReplyRealizer {
	if realizer != nil {
		realizer.promptVersion = strings.TrimSpace(version)
		realizer.promptHash = strings.TrimSpace(hash)
		realizer.promptSource = strings.TrimSpace(source)
	}
	return realizer
}

func (realizer *LLMReplyRealizer) PromptProvenance() (version, hash, source string) {
	if realizer == nil {
		return "", "", ""
	}
	return realizer.promptVersion, realizer.promptHash, realizer.promptSource
}

func (realizer *LLMReplyRealizer) Realize(ctx context.Context, req RealizationRequest) (RealizedTurn, error) {
	if realizer == nil || realizer.client == nil {
		return RealizedTurn{}, fmt.Errorf("reply realizer unavailable")
	}
	if req.Decision.Speech == nil {
		return RealizedTurn{}, fmt.Errorf("reply realizer received a silent decision")
	}
	messages, snapshot, err := realizer.buildMessages(req)
	if err != nil {
		return RealizedTurn{}, err
	}
	result, err := realizer.client.GenerateWithMessages(ctx, messages, 0.55)
	modelName := ""
	if realizer.client != nil {
		modelName = realizer.client.ModelName()
	}
	if err != nil {
		return RealizedTurn{ModelCall: &ModelCallTrace{Role: "realizer", Model: modelName, Error: err.Error()}}, err
	}
	modelCall := &ModelCallTrace{
		Role:             "realizer",
		Model:            modelName,
		PromptTokens:     result.PromptTokens,
		CompletionTokens: result.CompletionTokens,
		TotalTokens:      result.TotalTokens,
		UsageMissing:     result.UsageMissing,
		LatencyMS:        int(result.Duration.Milliseconds()),
	}
	text := strings.TrimSpace(result.Text)
	if text == "" {
		modelCall.Error = "empty output"
		modelCall.Fallback = "realizer_empty"
		return RealizedTurn{ModelCall: modelCall}, fmt.Errorf("reply realizer returned empty output")
	}
	return RealizedTurn{Text: text, Context: &snapshot, ModelCall: modelCall}, nil
}

// RealizeStream streams validated-free token deltas to emit; callers remain
// responsible for incremental validation and for cancelling via ctx/emit error.
func (realizer *LLMReplyRealizer) RealizeStream(ctx context.Context, req RealizationRequest, emit func(delta string) error) (RealizedTurn, error) {
	if realizer == nil || realizer.client == nil {
		return RealizedTurn{}, fmt.Errorf("reply realizer unavailable")
	}
	if req.Decision.Speech == nil {
		return RealizedTurn{}, fmt.Errorf("reply realizer received a silent decision")
	}
	messages, snapshot, err := realizer.buildMessages(req)
	if err != nil {
		return RealizedTurn{}, err
	}
	start := time.Now()
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	modelName := realizer.client.ModelName()
	modelCall := &ModelCallTrace{Role: "realizer", Model: modelName}
	var text strings.Builder
	usageMissing := true
	totalTokens, promptTokens, completionTokens := 0, 0, 0
	for chunk := range realizer.client.StreamWithMessages(streamCtx, messages, 0.55) {
		if chunk.Err != "" {
			modelCall.LatencyMS = int(time.Since(start).Milliseconds())
			modelCall.Error = chunk.Err
			return RealizedTurn{ModelCall: modelCall}, fmt.Errorf("reply realizer stream: %s", chunk.Err)
		}
		if chunk.Done {
			promptTokens = chunk.PromptTokens
			completionTokens = chunk.CompletionTokens
			totalTokens = chunk.TotalTokens
			usageMissing = totalTokens == 0 && promptTokens == 0 && completionTokens == 0
			break
		}
		if chunk.Text == "" {
			continue
		}
		text.WriteString(chunk.Text)
		if emit != nil {
			if emitErr := emit(chunk.Text); emitErr != nil {
				cancel()
				modelCall.LatencyMS = int(time.Since(start).Milliseconds())
				modelCall.Error = emitErr.Error()
				return RealizedTurn{ModelCall: modelCall}, emitErr
			}
		}
	}
	modelCall.LatencyMS = int(time.Since(start).Milliseconds())
	modelCall.PromptTokens = promptTokens
	modelCall.CompletionTokens = completionTokens
	modelCall.TotalTokens = totalTokens
	modelCall.UsageMissing = usageMissing
	trimmed := strings.TrimSpace(text.String())
	if trimmed == "" {
		if modelCall.Error == "" {
			modelCall.Error = "empty output"
		}
		modelCall.Fallback = "realizer_empty"
		return RealizedTurn{ModelCall: modelCall}, fmt.Errorf("reply realizer returned empty output")
	}
	return RealizedTurn{Text: trimmed, Context: &snapshot, ModelCall: modelCall}, nil
}

func (realizer *LLMReplyRealizer) buildMessages(req RealizationRequest) ([]llm.Message, contextasm.Snapshot, error) {
	content := req.Decision.Speech.Content
	blocks := []contextasm.Block{
		{
			Name: "persona", Role: "system", Content: strings.TrimSpace(realizer.systemPrompt),
			Protected: true, Version: realizer.promptVersion,
		},
		{
			Name: "relationship", Role: "user",
			Content: fmt.Sprintf("关系阶段：%s\n修复类别：%s\n沟通动作：%s",
				req.Decision.Relationship.Stage,
				req.Decision.Relationship.RepairCategory,
				joinActions(req.Decision.Actions),
			),
		},
		{
			Name: "memories", Role: "user",
			Content: fmt.Sprintf("可自然引用：%s", formatRelationshipMemories(req.Decision.Memories)),
		},
		{
			Name: "facts", Role: "user", Protected: true,
			Content: fmt.Sprintf("可靠底稿：%s\n必须保留：%s\n禁止新增：%s\n禁止触碰的话题：%s",
				req.ReliableText,
				strings.Join(content.RequiredAnchors, "；"),
				strings.Join(content.ForbiddenClaims, "；"),
				strings.Join(content.ForbiddenTopics, "；"),
			),
		},
		{
			Name: "content_policy", Role: "user", Protected: true,
			Content: fmt.Sprintf("表达目标：%s\n最多句数：%d\n最多字数：%d\n允许问句：%t\n分析深度：%s\n调侃范围：%s\n口语强度：%s\n称呼：%s",
				content.Goal,
				content.MaxSentences,
				content.MaxCharacters,
				content.QuestionAllowed,
				content.AnalysisDepth,
				content.BanterScope,
				content.ProfanityLevel,
				content.Addressing,
			),
		},
		{
			Name: "user_input", Role: "user", Protected: true,
			Content: fmt.Sprintf("用户原话：%s\n意图：%s", req.UserInput, req.Intent),
		},
	}
	assembled, err := contextasm.Assemble(blocks, realizer.contextPolicy, contextasm.Provenance{
		Version: realizer.promptVersion,
		Hash:    realizer.promptHash,
		Source:  realizer.promptSource,
	})
	if err != nil {
		return nil, contextasm.Snapshot{}, err
	}
	messages := []llm.Message{
		{Role: "system", Content: assembled.SystemText},
		{Role: "user", Content: assembled.UserText},
	}
	return messages, assembled.Snapshot, nil
}

func formatRelationshipMemories(memories []relationship.RelationshipMemory) string {
	formatted := make([]string, 0, 3)
	for _, memory := range memories {
		if len(formatted) == 3 {
			break
		}
		switch memory.Kind {
		case relationship.MemoryKindTasteEvidence:
			var payload relationship.TasteMemoryPayload
			if json.Unmarshal(memory.Payload, &payload) == nil && payload.Subject != "" {
				prefix := "偏好"
				if payload.Direction == "dislike" {
					prefix = "不喜欢"
				}
				formatted = append(formatted, prefix+payload.Subject)
			}
		case relationship.MemoryKindOpenThread:
			var payload relationship.OpenThreadMemoryPayload
			if json.Unmarshal(memory.Payload, &payload) == nil && payload.Topic != "" {
				formatted = append(formatted, "未完话题"+payload.Topic)
			}
		case relationship.MemoryKindSharedMoment:
			var payload relationship.SharedMomentMemoryPayload
			if json.Unmarshal(memory.Payload, &payload) == nil && payload.Summary != "" {
				formatted = append(formatted, "共同瞬间"+payload.Summary)
			}
		case relationship.MemoryKindMatchEpisode:
			var payload relationship.MatchEpisodePayload
			if json.Unmarshal(memory.Payload, &payload) == nil && payload.Summary != "" && !payload.Revoked {
				formatted = append(formatted, "比赛回忆"+payload.Summary)
			}
		}
	}
	if len(formatted) == 0 {
		return "无"
	}
	return strings.Join(formatted, "；")
}

func joinActions(actions []relationship.CommunicationAct) string {
	values := make([]string, 0, len(actions))
	for _, action := range actions {
		values = append(values, string(action))
	}
	return strings.Join(values, "+")
}
