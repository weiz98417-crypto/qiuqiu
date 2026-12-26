package companion

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"qiuqiu/internal/datasource"
	"qiuqiu/internal/encyclopedia"
	"qiuqiu/internal/llm"
	"qiuqiu/internal/matchstate"
)

// CuratedPriorityConfidence 是 Q17 裁决的策展优先阈值：
// 121 条策展条目命中置信度 >= 0.75 时优先逐字采信其权威口径，
// 未命中或低于阈值时平滑落入 676 篇足球百科 RAG 层。
const CuratedPriorityConfidence = 0.75

// EncyclopediaSearcher 抽象 676 篇足球百科 + 实体 + 72h 新闻双路检索接缝。
type EncyclopediaSearcher interface {
	HybridSearch(ctx context.Context, query string, topK int) (encyclopedia.SearchResult, error)
}

// WebSearchProvider 抽象可热开关的 MiMo 原生 web_search 兜底接缝。
type WebSearchProvider interface {
	Enabled() bool
	Search(ctx context.Context, query string) (string, error)
}

// EncyclopediaSynthesizer 将 Spotlighting 包裹后的检索参考资料消化成球球自然球友口语。
// 静态系统前缀完全冻结（KV-Cache 友好），动态资料与问题放 user 尾段。
type EncyclopediaSynthesizer struct {
	client     *llm.Client
	runtimeCtx *RuntimeContextProvider
}

func NewEncyclopediaSynthesizer(client *llm.Client) *EncyclopediaSynthesizer {
	if client == nil {
		return nil
	}
	return &EncyclopediaSynthesizer{client: client}
}

func (s *EncyclopediaSynthesizer) WithRuntimeContext(provider *RuntimeContextProvider) *EncyclopediaSynthesizer {
	if s != nil {
		s.runtimeCtx = provider
	}
	return s
}

const staticEncyclopediaSystemPrompt = `你是「球球」，用户的 AI 足球陪看数字球友。
说话像懂球、有观点、接地气的老朋友，不要客服腔，不要用学术编号 [1][2] 或 Markdown 列表，直接说适合口播的自然中文，控制在 2 到 4 句。
核心事实纪律：
1. 回答必须严格基于参考资料中的客观事实；参考资料里没提到的比分、年份、转会或细节，绝对不要编造，直接坦诚说明没查到或记不准。
2. 前台口播不要念出资料编号、文件名或 URL，用你自己的球友语气自然讲清楚重点。
3. 禁止恋爱化、排他化或客服腔，禁止提及模型、知识库、后台或提示词。
` + encyclopedia.ExternalContentDisciplineRule

func (s *EncyclopediaSynthesizer) Synthesize(ctx context.Context, userQuery, wrappedContext string) (string, error) {
	return s.SynthesizeWithContext(ctx, userQuery, wrappedContext, DynamicContext{})
}

func (s *EncyclopediaSynthesizer) SynthesizeWithContext(ctx context.Context, userQuery, wrappedContext string, dyn DynamicContext) (string, error) {
	if s == nil || s.client == nil {
		return "", fmt.Errorf("encyclopedia synthesizer unavailable")
	}
	sysPrompt := staticEncyclopediaSystemPrompt
	if s.runtimeCtx != nil {
		sysPrompt = s.runtimeCtx.StaticSystemPrefix(ctx, staticEncyclopediaSystemPrompt)
	}
	userPrompt := fmt.Sprintf("参考资料：\n%s\n\n球友提问：%s\n请用自然口语回答。", wrappedContext, strings.TrimSpace(userQuery))
	if strings.TrimSpace(dyn.AffectiveBlock) != "" {
		userPrompt += "\n球友背景参考（仅相关时自然提及）：" + strings.TrimSpace(dyn.AffectiveBlock)
	}
	messages := []llm.Message{
		{Role: "system", Content: sysPrompt},
		{Role: "user", Content: userPrompt},
	}
	res, err := s.client.GenerateWithMessagesLimit(ctx, messages, 0.45, 220)
	if err != nil {
		return "", err
	}
	cleaned := llm.StripToolCallTags(res.Text)
	if cleaned == "" {
		return "", fmt.Errorf("encyclopedia synthesizer returned empty output")
	}
	return cleaned, nil
}

// WithEncyclopedia 挂载 676 篇足球百科 RAG 层与自然口语合成器。
func (a *Agent) WithEncyclopedia(searcher EncyclopediaSearcher, synth *EncyclopediaSynthesizer) *Agent {
	a.encyclopedia = searcher
	a.encyclopediaSynth = synth
	return a
}

// WithLiveFootballQuerier 挂载跨场次免费实时足球数据源（football-data.org + TheSportsDB）。
func (a *Agent) WithLiveFootballQuerier(q *datasource.LiveFootballQuerier) *Agent {
	a.liveQuerier = q
	return a
}

// WithWebSearch 挂载可热开关的 MiMo 原生联网搜索兜底。
func (a *Agent) WithWebSearch(ws WebSearchProvider) *Agent {
	a.webSearch = ws
	return a
}

func (a *Agent) activeMatchGuard(ctx context.Context, matchID string) datasource.ActiveMatchGuard {
	guard := datasource.ActiveMatchGuard{MatchID: matchID}
	if matchID == "" || matchID == "lounge" || a.tools == nil {
		return guard
	}
	snap, err := a.tools.Snapshot(ctx, matchID)
	if err != nil {
		return guard
	}
	guard.HomeTeam = snap.HomeTeam
	guard.AwayTeam = snap.AwayTeam
	guard.InPlay = isLiveInPlayPeriod(snap.Period)
	return guard
}

func isLiveInPlayPeriod(period string) bool {
	switch strings.ToLower(strings.TrimSpace(period)) {
	case "first_half", "second_half", "extra_time", "penalties", "in_play", "live":
		return true
	default:
		return false
	}
}

// tryLiveFootballQuery 判断提问是否属于跨场次联赛积分/赛程/近期完赛查询，并严格执行防剧透守卫。
func (a *Agent) tryLiveFootballQuery(ctx context.Context, req AgentBoundaryRequest, trace *Trace) (string, bool) {
	if a.liveQuerier == nil || !a.liveQuerier.Enabled() {
		return "", false
	}
	text := strings.TrimSpace(req.Text)
	wantsStandings := strings.Contains(text, "积分榜") || strings.Contains(text, "排第几") || strings.Contains(text, "排名")
	wantsFixtures := strings.Contains(text, "赛程") || strings.Contains(text, "下场") || strings.Contains(text, "什么时候踢")
	wantsRecentScore := strings.Contains(text, "最近一场") || strings.Contains(text, "上轮") || strings.Contains(text, "比分")
	if !wantsStandings && !wantsFixtures && !wantsRecentScore {
		return "", false
	}
	compName, compCode := datasource.DetectCompetitionCode(text)
	if compCode == "" {
		return "", false
	}
	guard := a.activeMatchGuard(ctx, req.MatchID)
	if datasource.IsBlockedByActiveMatch(text, guard) {
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{
			Name: "live_football.blocked_spoiler",
			Args: map[string]string{"matchId": req.MatchID, "competition": compCode},
		})
		return "", false
	}

	var (
		res datasource.LiveQueryResult
		err error
	)
	switch {
	case wantsStandings:
		res, err = a.liveQuerier.QueryStandings(ctx, compName, compCode)
	case wantsFixtures:
		res, err = a.liveQuerier.QueryCompetitionMatches(ctx, compName, compCode, "SCHEDULED", "")
	default:
		res, err = a.liveQuerier.QueryCompetitionMatches(ctx, compName, compCode, "FINISHED", "")
	}
	if err != nil || res.Degraded || strings.TrimSpace(res.Summary) == "" {
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{
			Name: "live_football.degraded",
			Args: map[string]string{"competition": compCode, "reason": res.Reason},
		})
		return "", false
	}
	trace.ToolCalls = append(trace.ToolCalls, ToolCall{
		Name: "live_football.query",
		Args: map[string]string{"source": res.Source, "kind": res.Kind, "competition": compCode},
	})
	nonce := encyclopedia.NewNonce()
	wrapped := encyclopedia.WrapToolResult(nonce, "live_football_"+res.Kind, res.Summary)
	if a.encyclopediaSynth != nil {
		dyn := a.dynamicTurnContext(ctx, req.UserID, req.MatchID, false, req.Now)
		if spoken, sErr := a.encyclopediaSynth.SynthesizeWithContext(ctx, text, wrapped, dyn); sErr == nil && spoken != "" {
			return spoken, true
		}
	}
	return res.Summary, true
}

// tryEncyclopediaAnswer 执行 676 篇足球百科 RAG + Spotlighting 合成 + 联网搜索兜底。
func (a *Agent) tryEncyclopediaAnswer(ctx context.Context, req AgentBoundaryRequest, trace *Trace) (string, bool) {
	// 1. 先检查是否为跨场次免费实时联赛查询（带当前场次防剧透守卫）
	if liveReply, ok := a.tryLiveFootballQuery(ctx, req, trace); ok {
		trace.Reason = ReasonEncyclopediaLiveData
		return liveReply, true
	}

	// 2. 检索 676 篇足球百科 + 实体卡 + 72h RSS 新闻
	if a.encyclopedia != nil {
		searchCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		res, err := a.encyclopedia.HybridSearch(searchCtx, req.Text, encyclopedia.DefaultTopK)
		cancel()
		if err == nil && !res.NoMatch && len(res.Hits) > 0 {
			citsJSON, _ := json.Marshal(res.Citations)
			args := map[string]string{
				"hits":       fmt.Sprintf("%d", len(res.Hits)),
				"rerankUsed": fmt.Sprintf("%t", res.RerankUsed),
				"citations":  string(citsJSON),
			}
			if res.Degraded {
				args["degraded"] = res.DegradeReason
			}
			trace.ToolCalls = append(trace.ToolCalls, ToolCall{
				Name: "encyclopedia.search",
				Args: args,
			})
			nonce := encyclopedia.NewNonce()
			wrapped := encyclopedia.WrapKnowledge(nonce, res.Hits)
			if a.encyclopediaSynth != nil {
				dyn := a.dynamicTurnContext(ctx, req.UserID, req.MatchID, false, req.Now)
				synthCtx, sCancel := context.WithTimeout(ctx, 8*time.Second)
				spoken, sErr := a.encyclopediaSynth.SynthesizeWithContext(synthCtx, req.Text, wrapped, dyn)
				sCancel()
				if sErr == nil && spoken != "" {
					trace.Reason = ReasonEncyclopediaAnswered
					return spoken, true
				}
			}
			// 合成器缺席/失败时退回首条检索摘要（截断保证口播简洁）
			fallback := strings.TrimSpace(res.Hits[0].Body)
			if runes := []rune(fallback); len(runes) > 140 {
				fallback = string(runes[:140]) + "。"
			}
			trace.Reason = ReasonEncyclopediaAnswered
			return fallback, true
		}
	}

	// 3. 可热开关 MiMo 原生 web_search 兜底：仅非赛中进行中启用（防剧透 + 控延迟）
	guard := a.activeMatchGuard(ctx, req.MatchID)
	if a.webSearch != nil && a.webSearch.Enabled() && !guard.InPlay {
		wsCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
		summary, err := a.webSearch.Search(wsCtx, req.Text)
		cancel()
		if err == nil && strings.TrimSpace(summary) != "" {
			trace.ToolCalls = append(trace.ToolCalls, ToolCall{
				Name: "web_search.mimo",
				Args: map[string]string{"matchId": req.MatchID},
			})
			nonce := encyclopedia.NewNonce()
			wrapped := encyclopedia.WrapToolResult(nonce, "web_search", summary)
			if a.encyclopediaSynth != nil {
				dyn := a.dynamicTurnContext(ctx, req.UserID, req.MatchID, false, req.Now)
				if spoken, sErr := a.encyclopediaSynth.SynthesizeWithContext(ctx, req.Text, wrapped, dyn); sErr == nil && spoken != "" {
					trace.Reason = ReasonWebSearchAnswered
					return spoken, true
				}
			}
			trace.Reason = ReasonWebSearchAnswered
			return summary, true
		}
	}

	return "", false
}

// LoungeMatchID 是日常「找球球聊球」模式的内置常驻虚拟场次 ID（单一定义收敛在 matchstate）。
const LoungeMatchID = matchstate.LoungeMatchID

// IsLoungeMatch 判断是否处于无比赛日常聊球模式。
func IsLoungeMatch(matchID string) bool {
	return matchstate.IsLoungeMatch(matchID)
}
