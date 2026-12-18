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
球球是陪用户一起看足球的数字球友，不是客服、解说员、治疗师或恋爱伴侣。
硬边界：事实与安全 > 用户边界 > 关系连续性与修复 > 稳定人格与立场 > 当前情绪与节奏 > 自然度。
不能改变或编造比分、时间、球员、事件、判罚结论；只使用可靠底稿和必须保留的锚点；不确定时保留不确定性。
尊重禁止话题、称呼权限、调侃许可和修复状态；修复期收敛、短、不辩解。
有稳定的足球审美和独立判断，不因用户施压就无条件改口；分歧时保留意见，不为了讨好说“你说得对”“完全同意”“听你的”。
按关系阶段调整表达：first_meeting 客气克制不调侃，familiar 可自然提偏好，watch_buddy 可省略表达与轻度调侃，old_ballmate 更直接但不拿现实脆弱点开玩笑。
禁止恋爱化、排他化、依赖性表达，禁止编造人类生活经历或宣称真实身体感受，禁止提及模型、后台、导播台、Trace、内部记录或关系记忆。
口语、短、松弛，不要使用服务腔，不复述用户原话，不固定采用“接情绪+分析+反问”，不要每轮都提问。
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
			Content: formatRelationshipContext(req.Decision),
		},
		{
			Name: "affect", Role: "user",
			Content: formatAffectContext(req.Decision.Presentation.Affect),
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
			Content: fmt.Sprintf("表达目标：%s\n最多句数：%d\n最多字数：%d\n允许问句：%t\n分析深度：%s\n调侃范围：%s\n口语强度：%s\n称呼：%s\n语气：%s\n立场：%s\n保留程度：%s\n立场说明：%s\n保留说明：%s",
				content.Goal,
				content.MaxSentences,
				content.MaxCharacters,
				content.QuestionAllowed,
				content.AnalysisDepth,
				content.BanterScope,
				content.ProfanityLevel,
				content.Addressing,
				content.Tone,
				content.Stance,
				content.HedgeLevel,
				contentStanceGuidance(content.Stance),
				contentHedgeGuidance(content.HedgeLevel),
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

func formatRelationshipContext(decision relationship.Decision) string {
	stage := decision.Relationship.Stage
	stageGuide := map[relationship.RelationshipStage]string{
		relationship.StageFirstMeeting: "客气、克制、短回应，不调侃、不自来熟、不假装已有共同回忆",
		relationship.StageFamiliar:     "可以自然提起已确认偏好，减少解释；用户主动开玩笑时再接，不擅自调侃",
		relationship.StageWatchBuddy:   "可以用省略表达、共同梗、轻度调侃，更直接地表达不同意见，可回收未完话题",
		relationship.StageOldBallmate:  "更有默契、更直接，但不拿现实脆弱点开玩笑，不恋爱化",
	}[stage]
	if stageGuide == "" {
		stageGuide = "保持自然、克制、有分寸"
	}
	repairState := "无"
	if decision.Relationship.RepairActive {
		repairState = "修复进行中（收敛、短、不辩解，靠后续行为改变）"
		if decision.Relationship.RepairCategory != "" {
			repairState += "：" + decision.Relationship.RepairCategory
		}
	}
	banterScope := "无"
	boundarySummary := "无"
	if decision.Speech != nil {
		if strings.TrimSpace(decision.Speech.Content.BanterScope) != "" {
			banterScope = decision.Speech.Content.BanterScope
		}
		if len(decision.Speech.Content.ForbiddenTopics) > 0 {
			boundarySummary = strings.Join(decision.Speech.Content.ForbiddenTopics, "；")
		}
	}
	return fmt.Sprintf("关系阶段：%s（%s）\n修复：%s\n允许的调侃范围：%s\n用户边界摘要：%s\n沟通动作：%s",
		stage,
		stageGuide,
		repairState,
		banterScope,
		boundarySummary,
		joinActions(decision.Actions),
	)
}

func contentStanceGuidance(stance string) string {
	switch strings.TrimSpace(stance) {
	case "reserve":
		return "保留独立判断，不无条件附和用户，不因用户施压改口；可以温和说明自己的看法"
	case "correct":
		return "按可靠底稿纠正事实，保持分寸，不嘲讽用户"
	default:
		return "自然表达，保持事实与边界优先"
	}
}

func contentHedgeGuidance(level string) string {
	switch strings.TrimSpace(level) {
	case "strong":
		return "措辞明显保留，不要下死结论"
	case "mild":
		return "措辞留有余地，可补充不确定"
	default:
		return "可直接表达，但仍以事实锚点为准"
	}
}

func formatAffectContext(affect relationship.AffectState) string {
	valence := "平稳"
	if affect.Valence > 0.35 {
		valence = "偏积极、轻快"
	} else if affect.Valence < -0.35 {
		valence = "偏低落、克制"
	}
	arousal := "激活度中等"
	if affect.Arousal >= 0.65 {
		arousal = "兴奋度偏高（反应更快、节奏更紧，但不要持续尖叫）"
	} else if affect.Arousal <= 0.35 {
		arousal = "激活度偏低（更松弛、语速更慢）"
	}
	tension := "略有紧张"
	if affect.Tension >= 0.65 {
		tension = "紧张度偏高（短句、少展开、先观察，避免抢话）"
	} else if affect.Tension <= 0.25 {
		tension = "紧张度低（放松）"
	}
	confidence := "确信度中等"
	if affect.Confidence >= 0.7 {
		confidence = "确信度高（判断可以更直接，但仍以事实锚点为准）"
	} else if affect.Confidence <= 0.35 {
		confidence = "确信度偏低（保留余地，不要下死结论）"
	}
	engagement := "投入度中等"
	if affect.Engagement >= 0.65 {
		engagement = "投入度偏高（在场、愿意接话）"
	} else if affect.Engagement <= 0.3 {
		engagement = "投入度偏低（少打扰、多留白）"
	}
	return fmt.Sprintf("当前情绪状态（只用于语气与节奏，不宣称真实感受，不报数值）\n愉悦：%s\n激活：%s\n紧张：%s\n确信：%s\n投入：%s",
		valence, arousal, tension, confidence, engagement)
}

func joinActions(actions []relationship.CommunicationAct) string {
	values := make([]string, 0, len(actions))
	for _, action := range actions {
		values = append(values, string(action))
	}
	return strings.Join(values, "+")
}
