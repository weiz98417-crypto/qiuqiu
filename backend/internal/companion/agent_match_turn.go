package companion

import (
	"context"
	"encoding/json"
	"fmt"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/relationship"
	"strings"
	"time"
)

func (a *Agent) HandleMatchEvent(ctx context.Context, req MatchEventRequest) (ProactiveResponse, error) {
	plan, err := a.Plan(ctx, TurnInput{Kind: TurnKindMatchEvent, MatchEvent: &req})
	if err != nil {
		return ProactiveResponse{}, err
	}
	decision := relationship.Decision{}
	if plan.Decision != nil {
		decision = *plan.Decision
	}
	return ProactiveResponse{Reply: plan.Reply, Trace: plan.Trace, Decision: decision, Presentation: plan.Presentation}, nil
}

func (a *Agent) handleMatchEvent(ctx context.Context, req MatchEventRequest) (ProactiveResponse, error) {
	if req.Now.IsZero() {
		req.Now = time.Now().UTC()
	}
	start := time.Now()
	deliveryKey := matchstate.DeliveryKey(req.Event)
	trace := Trace{
		ID:             stableTraceID(req.UserID, req.Event.MatchID, "match:"+deliveryKey),
		MatchID:        req.Event.MatchID,
		UserID:         req.UserID,
		Input:          req.Event.Description,
		Intent:         IntentMatchReaction,
		CreatedAt:      req.Now,
		RetrievedEvent: []string{req.Event.ID},
		Reason:         "relationship_match_observation_pending",
	}
	if err := a.tools.WriteTrace(ctx, trace); err != nil {
		return ProactiveResponse{}, err
	}
	decision, err := a.observeMatchEvent(
		ctx,
		req.UserID,
		req.Event,
		req.Snapshot,
		req.OutputAllowed,
		req.Critical,
		req.Manual,
		req.UserSpeaking,
		req.NormalCooldownSeconds,
		req.Now,
	)
	if err != nil {
		return ProactiveResponse{}, err
	}
	trace.Reason = "relationship_match_reaction"
	if req.Critical && decision.ID != "" && decision.FactRevision != deliveryKey {
		req.OutputAllowed = false
		trace.Reason = "critical_fact_refresh_limit"
	}
	if decision.ID != "" {
		trace.RelationshipDecision = &decision
		trace.Talkativeness = relationship.NormalizeTalkativeness(decision.Relationship.Talkativeness)
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "relationship.apply", Args: map[string]string{"status": "ok", "decisionId": decision.ID}})
	} else {
		trace.Reason = "operator_event_proactive_line"
	}
	reply := ""
	if req.OutputAllowed && (decision.ID == "" || decision.Speech != nil) {
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{
			"eventId": req.Event.ID, "deliveryKey": deliveryKey, "eventType": req.Event.EventType, "clock": req.Event.Clock,
		}})
		reply = req.Event.ProactiveText
		if strings.TrimSpace(reply) == "" {
			reply = fallbackProactive(req.Event, req.Snapshot)
		}
	} else if trace.Reason != "critical_fact_refresh_limit" {
		trace.Reason = "relationship_match_observed_silent"
		if decision.ID != "" && relationshipDecisionHasReason(decision, "talkativeness_quiet") {
			trace.Reason = "talkativeness_quiet"
		}
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{
			"eventId": req.Event.ID, "deliveryKey": deliveryKey, "eventType": req.Event.EventType, "mode": "silence", "reason": trace.Reason,
		}})
	}
	trace.Output = reply
	trace.LatencyMS = int(time.Since(start).Milliseconds())
	trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "trace.write_decision", Args: map[string]string{
		"matchId": req.Event.MatchID,
		"traceId": trace.ID,
	}})
	if err := a.tools.WriteTrace(ctx, trace); err != nil {
		return ProactiveResponse{}, err
	}
	return ProactiveResponse{
		Reply:        reply,
		Trace:        trace,
		Decision:     decision,
		Presentation: decision.Presentation,
	}, nil
}

func (a *Agent) observeMatchEvent(ctx context.Context, userID string, ev matchstate.MatchEvent, snapshot matchstate.Snapshot, outputAllowed, critical, manual, userSpeaking bool, normalCooldownSeconds int, now time.Time) (relationship.Decision, error) {
	if a == nil || a.director == nil {
		return relationship.Decision{}, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	deliveryKey := matchstate.DeliveryKey(ev)
	signalID := "match:" + userID + ":" + ev.ID
	return a.director.Apply(ctx, relationship.Signal{
		ID:           signalID,
		TraceID:      stableTraceID(userID, ev.MatchID, "match:"+deliveryKey),
		Kind:         relationship.SignalMatchEvent,
		UserID:       userID,
		MatchID:      ev.MatchID,
		OccurredAt:   now,
		ReceivedAt:   time.Now().UTC(),
		FactRevision: deliveryKey,
		Episode:      buildMatchEpisodeInput(ev, snapshot),
		Match: &relationship.MatchSignal{
			EventID:               ev.ID,
			FactID:                ev.FactID,
			FactStatus:            string(ev.FactStatus),
			EventType:             ev.EventType,
			Intensity:             ev.Intensity,
			Confirmed:             ev.Confirmed,
			OutputAllowed:         outputAllowed,
			Critical:              critical,
			Manual:                manual,
			UserSpeaking:          userSpeaking,
			NormalCooldownSeconds: normalCooldownSeconds,
			Description:           ev.Description,
			TeamName:              ev.TeamName,
			PlayerName:            ev.PlayerName,
			RevisionOf:            ev.RevisionOf,
		},
		Grounding: relationship.GroundedContent{
			Intent:         string(IntentRecentEvent),
			ReliableText:   ev.ProactiveText,
			FactMode:       relationship.FactModeDeterministic,
			SourceEventIDs: []string{ev.ID},
		},
	})
}

// ObserveEpisodeFactChange feeds a retracted/corrected fact to the director so
// existing match_episode memories remove the affected event deterministically.
func (a *Agent) ObserveEpisodeFactChange(ctx context.Context, userID string, ev matchstate.MatchEvent, now time.Time) error {
	if a == nil || a.director == nil {
		return nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	revision := fmt.Sprintf("%d:%s", ev.FactRevision, ev.FactStatus)
	signalID := "episode-fact:" + userID + ":" + ev.ID + ":" + revision
	_, err := a.director.Apply(ctx, relationship.Signal{
		ID:           signalID,
		Kind:         relationship.SignalMatchEvent,
		UserID:       userID,
		MatchID:      ev.MatchID,
		OccurredAt:   now,
		ReceivedAt:   time.Now().UTC(),
		FactRevision: revision,
		Match: &relationship.MatchSignal{
			EventID:     ev.ID,
			FactID:      ev.FactID,
			FactStatus:  string(ev.FactStatus),
			EventType:   ev.EventType,
			Description: ev.Description,
			TeamName:    ev.TeamName,
			PlayerName:  ev.PlayerName,
			RevisionOf:  ev.RevisionOf,
			EpisodeOnly: true,
		},
		Grounding: relationship.GroundedContent{
			Intent:         string(IntentRecentEvent),
			FactMode:       relationship.FactModeDeterministic,
			SourceEventIDs: []string{ev.ID},
		},
	})
	return err
}

func episodePhaseForEventType(eventType string) string {
	switch strings.ToLower(strings.TrimSpace(eventType)) {
	case "halftime", "half_time":
		return "halftime"
	case "fulltime", "full_time", "finished", "match_end":
		return "fulltime"
	default:
		return ""
	}
}

func episodeEventPublicConfirmed(ev matchstate.MatchEvent) bool {
	if ev.Status != "" && ev.Status != "active" {
		return false
	}
	if ev.Visibility != "" && ev.Visibility != "public" {
		return false
	}
	if ev.FactStatus == matchstate.FactStatusRevoked || ev.FactStatus == matchstate.FactStatusConflict || ev.FactStatus == matchstate.FactStatusProvisional {
		return false
	}
	return ev.Confirmed || ev.FactStatus == matchstate.FactStatusConfirmed || ev.FactStatus == matchstate.FactStatusReconciled
}

func isEpisodePhaseEventType(eventType string) bool {
	switch strings.ToLower(strings.TrimSpace(eventType)) {
	case "halftime", "half_time", "fulltime", "full_time", "finished", "match_end", "operator_note":
		return true
	default:
		return false
	}
}

func buildMatchEpisodeInput(ev matchstate.MatchEvent, snapshot matchstate.Snapshot) *relationship.MatchEpisodeInput {
	phase := episodePhaseForEventType(ev.EventType)
	if phase == "" || !episodeEventPublicConfirmed(ev) {
		return nil
	}
	home := strings.TrimSpace(snapshot.HomeTeam)
	away := strings.TrimSpace(snapshot.AwayTeam)
	if home == "" && away == "" {
		return nil
	}
	score := fmt.Sprintf("%d-%d", snapshot.Score.Home, snapshot.Score.Away)
	events := make([]relationship.MatchEpisodeEvent, 0, 6)
	seen := make(map[string]bool)
	// Snapshot key events are newest-first; reverse to chronological order.
	source := snapshot.KeyEvents
	if len(source) == 0 {
		source = snapshot.RecentEvents
	}
	for index := len(source) - 1; index >= 0; index-- {
		item := source[index]
		if item.ID == ev.ID || !episodeEventPublicConfirmed(item) || isEpisodePhaseEventType(item.EventType) {
			continue
		}
		key := item.ID
		if key == "" {
			key = item.FactID + "|" + item.EventType + "|" + item.Description
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		events = append(events, relationship.MatchEpisodeEvent{
			FactID:       item.FactID,
			EventID:      item.ID,
			FactRevision: item.FactRevision,
			EventType:    item.EventType,
			Description:  item.Description,
			PlayerName:   item.PlayerName,
			TeamName:     item.TeamName,
			Clock:        item.Clock,
		})
		if len(events) == 6 {
			break
		}
	}
	return &relationship.MatchEpisodeInput{
		MatchID:      ev.MatchID,
		Phase:        phase,
		HomeTeam:     home,
		AwayTeam:     away,
		Score:        score,
		Competition:  snapshot.Competition,
		KeyEvents:    events,
		FactRevision: matchstate.DeliveryKey(ev),
	}
}

func (a *Agent) HandleFirstMeeting(ctx context.Context, req FirstMeetingRequest) (ProactiveResponse, error) {
	plan, err := a.Plan(ctx, TurnInput{Kind: TurnKindFirstMeeting, FirstMeeting: &req})
	if err != nil {
		return ProactiveResponse{}, err
	}
	decision := relationship.Decision{}
	if plan.Decision != nil {
		decision = *plan.Decision
	}
	return ProactiveResponse{Reply: plan.Reply, Trace: plan.Trace, Decision: decision, Presentation: plan.Presentation}, nil
}

func (a *Agent) handleFirstMeeting(ctx context.Context, req FirstMeetingRequest) (ProactiveResponse, error) {
	startedAt := time.Now()
	if req.Now.IsZero() {
		req.Now = startedAt
	}
	signalID := strings.TrimSpace(req.SignalID)
	if signalID == "" {
		signalID = "session:" + req.UserID + ":" + req.MatchID
	}
	reply := firstMeetingGreeting(req.Nickname, req.FavoriteTeam)
	trace := Trace{
		ID:        stableTraceID(req.UserID, req.MatchID, signalID),
		MatchID:   req.MatchID,
		UserID:    req.UserID,
		Input:     "first_meeting",
		Intent:    IntentSmalltalk,
		Output:    reply,
		Reason:    "first_meeting_welcome",
		CreatedAt: req.Now,
		ToolCalls: []ToolCall{
			{Name: "response.emit_companion_reply", Args: map[string]string{"source": "first_meeting"}},
			{Name: "trace.write_decision", Args: map[string]string{"matchId": req.MatchID}},
		},
	}
	if a.director != nil {
		decision, err := a.ObserveSession(ctx, signalID, req.UserID, req.MatchID, req.Now)
		if err == nil {
			trace.RelationshipDecision = &decision
			trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "relationship.apply", Args: map[string]string{"status": "ok", "decisionId": decision.ID}})
			if decision.Relationship.GreetingDelivered {
				reply = ""
				trace.Output = ""
				trace.Reason = "first_meeting_already_delivered"
				trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{
					"mode": "silence", "reason": "already_delivered",
				}})
			} else if a.realizer != nil && decision.Speech != nil {
				reply = a.realizeReply(ctx, AgentBoundaryRequest{
					MatchID: req.MatchID,
					UserID:  req.UserID,
					Text:    "first_meeting",
				}, IntentSmalltalk, reply, nil, decision, &trace)
				trace.Output = reply
			}
		} else {
			trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "relationship.apply", Args: map[string]string{"status": "error", "reason": err.Error()}})
		}
	}
	trace.LatencyMS = int(time.Since(startedAt).Milliseconds())
	if err := a.tools.WriteTrace(ctx, trace); err != nil {
		return ProactiveResponse{}, err
	}
	response := ProactiveResponse{Reply: reply, Trace: trace}
	if trace.RelationshipDecision != nil {
		response.Decision = *trace.RelationshipDecision
		response.Presentation = trace.RelationshipDecision.Presentation
	}
	return response, nil
}

func (a *Agent) ObserveSession(ctx context.Context, signalID, userID, matchID string, now time.Time) (relationship.Decision, error) {
	if a == nil || a.director == nil {
		return relationship.Decision{}, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return a.director.Apply(ctx, relationship.Signal{
		ID:         signalID,
		Kind:       relationship.SignalSessionOpened,
		UserID:     userID,
		MatchID:    matchID,
		OccurredAt: now,
		ReceivedAt: time.Now().UTC(),
		Grounding: relationship.GroundedContent{
			Intent:   string(IntentSmalltalk),
			FactMode: relationship.FactModeNone,
		},
	})
}

func (a *Agent) ObserveDelivery(ctx context.Context, signalID, userID, matchID, decisionID, state, purpose string, usedMemoryIDs []string, now time.Time) (relationship.Decision, error) {
	if a == nil || a.director == nil {
		return relationship.Decision{}, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return a.director.Apply(ctx, relationship.Signal{
		ID:         signalID,
		Kind:       relationship.SignalDeliveryResult,
		UserID:     userID,
		MatchID:    matchID,
		OccurredAt: now,
		ReceivedAt: time.Now().UTC(),
		Delivery: &relationship.DeliverySignal{
			DecisionID:    decisionID,
			State:         state,
			Purpose:       purpose,
			UsedMemoryIDs: append([]string(nil), usedMemoryIDs...),
		},
	})
}

func isCriticalMatchEvent(eventType string) bool {
	switch eventType {
	case "goal", "penalty", "penalty_awarded", "red_card", "var_result", "goal_cancelled", "match_end":
		return true
	default:
		return false
	}
}

func firstMeetingGreeting(nickname, favoriteTeam string) string {
	nickname = shortLabel(nickname, 20)
	favoriteTeam = shortLabel(favoriteTeam, 24)
	if nickname != "" && favoriteTeam != "" {
		return fmt.Sprintf("嗨，%s，我叫球球。你看%s，那这场应该有得聊。", nickname, favoriteTeam)
	}
	if nickname != "" {
		return fmt.Sprintf("嗨，%s，我叫球球。第一次一起看球，先看着。", nickname)
	}
	return "嗨，我叫球球。第一次一起看球，先看着。"
}

func shortLabel(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) > limit {
		runes = runes[:limit]
	}
	return string(runes)
}

func (a *Agent) applyDecision(ctx context.Context, req AgentBoundaryRequest, intent Intent, reply string, requiredAnchors []string, recentPhraseHashes []uint64, trace *Trace) *relationship.Decision {
	if a.director == nil || trace == nil {
		return nil
	}
	signalID := strings.TrimSpace(req.SignalID)
	if signalID == "" {
		signalID = "turn:" + trace.ID
	}
	factMode := relationship.FactModeNone
	if len(requiredAnchors) > 0 {
		factMode = relationship.FactModeAnchored
	}
	if trace.Claim != nil && trace.Claim.Status == ClaimStatusUnverified {
		factMode = relationship.FactModeUnverified
	} else if trace.Claim != nil || isFactIntent(intent) {
		factMode = relationship.FactModeDeterministic
	}
	decision, err := a.director.Apply(ctx, relationship.Signal{
		ID:           signalID,
		TraceID:      trace.ID,
		Kind:         relationship.SignalUserTurn,
		UserID:       req.UserID,
		MatchID:      req.MatchID,
		OccurredAt:   trace.CreatedAt,
		ReceivedAt:   time.Now().UTC(),
		FactRevision: strings.Join(trace.RetrievedEvent, ","),
		User:         &relationship.UserSignal{Text: req.Text},
		Grounding: relationship.GroundedContent{
			Intent:             string(intent),
			ReliableText:       reply,
			RequiredAnchors:    append([]string(nil), requiredAnchors...),
			FactMode:           factMode,
			SourceEventIDs:     append([]string(nil), trace.RetrievedEvent...),
			RecentPhraseHashes: append([]uint64(nil), recentPhraseHashes...),
		},
	})
	if err != nil {
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "relationship.apply", Args: map[string]string{"status": "error", "reason": err.Error()}})
		return nil
	}
	trace.RelationshipDecision = &decision
	trace.MemoryRecall = decision.MemoryRecall
	trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "relationship.apply", Args: map[string]string{"status": "ok", "decisionId": decision.ID}})
	return &decision
}

func isFactIntent(intent Intent) bool {
	switch intent {
	case IntentMatchClaim, IntentMatchStatus, IntentRecentEvent, IntentFollowUp, IntentPlayerQuestion:
		return true
	default:
		return false
	}
}

func reliableFallbackForDecision(input string, intent Intent, original string, decision relationship.Decision) string {
	if hasCommunicationAct(decision.Actions, relationship.ActRecall) {
		if topic := recalledOpenThreadTopic(decision.Memories); topic != "" {
			return "上次说到" + topic + "，接着聊。"
		}
	}
	if hasCommunicationAct(decision.Actions, relationship.ActRepair) {
		switch decision.Relationship.RepairCategory {
		case "over_analysis":
			return "行，收住。刚才确实说多了。"
		case "repetition":
			return "对，这句我又说顺嘴了。收掉。"
		case "banter_boundary":
			return "行，这个不拿你开玩笑了。"
		default:
			return "行，刚才那下没接好。我收住。"
		}
	}
	if hasCommunicationAct(decision.Actions, relationship.ActAsk) {
		return "这点我记住。你更吃哪一点？"
	}
	if intent == IntentEmotionReaction {
		return emotionReactionReply(input)
	}
	if intent == IntentPersonalShare {
		return personalShareReply(input)
	}
	if intent == IntentSmalltalk {
		return smalltalkFallbackReply(input)
	}
	return original
}

func smalltalkFallbackReply(input string) string {
	switch {
	case isAudioConnectionCheck(input):
		return "听得到。"
	case isPresenceCheck(input):
		return "在，听着呢。"
	case isCompanionStateCompliment(input):
		return "被你看出来了，今天状态确实不错。"
	case isCompanionDirectedSmalltalk(input) && containsAny(input, "有点意思", "挺有意思", "真有意思"):
		return "那我就当你是在夸我了。"
	case isCompanionDirectedSmalltalk(input):
		return "这句我收下了。"
	case isNonLiteralMatchAside(input):
		return "知道，你是在逗我。"
	case isGreeting(input):
		return greetingReply(input)
	case containsAny(input, "陪我看", "一起看", "陪我聊"):
		return "行，陪你看着。"
	case containsAny(input, "继续", "接着"):
		return "嗯，接着看。"
	case containsAny(input, "先看", "看看比赛", "看球"):
		return "行，先看着。"
	case containsAny(input, "谢谢", "谢了", "多谢"):
		return "客气什么。"
	case containsAny(input, "累", "困", "难受", "烦", "不舒服"):
		return "听着就不太顺，先缓口气。"
	case containsAny(input, "开心", "高兴", "爽", "兴奋"):
		return "听出来了，你这会儿心情是真不错。"
	default:
		return "嗯，我听着呢。"
	}
}

func personalShareReply(input string) string {
	switch {
	case containsAny(input, "打进", "踢进", "进球", "赢了", "赢啦", "拿下", "成功", "做到了"):
		return "可以啊，这下够你得意一阵了。"
	case containsAny(input, "累", "困", "难受", "烦", "输了", "不舒服"):
		return "听着就不太顺，先缓口气。"
	case containsAny(input, "开心", "高兴", "爽", "兴奋"):
		return "听出来了，你这会儿心情是真不错。"
	case containsAny(input, "喜欢", "支持", "更看好"):
		return "行，这个立场我记住了。"
	default:
		return "这话我听进去了。"
	}
}

func emotionReactionReply(input string) string {
	switch {
	case isDisbeliefReaction(input):
		return "真的假的？你是说刚刚那一下吗？"
	case containsAny(input, "紧张", "悬", "绷"):
		return "这一下是真绷着。先看这波。"
	case containsAny(input, "好球", "精彩", "厉害", "太棒", "神了", "绝了"):
		return "这一下有点东西。"
	case containsAny(input, "漂亮", "舒服"):
		return "嗯，这一下真漂亮。"
	case containsAny(input, "牛", "太激动", "上头"):
		return "这下确实顶。"
	default:
		return "嗯，这一下有感觉。"
	}
}

func isGroundedMatchReaction(input string) bool {
	lower := strings.ToLower(strings.TrimSpace(input))
	if !containsMatchReactionCue(lower) {
		return false
	}
	return containsMatchFactLanguage(lower) || containsAny(lower,
		"这球", "这个球", "这一球", "那球", "那个球", "那一球", "这一下", "那一下", "这脚", "那脚", "这一脚", "那一脚",
	)
}

func containsMatchReactionCue(input string) bool {
	return containsAny(strings.ToLower(strings.TrimSpace(input)),
		"漂亮", "舒服", "精彩", "好球", "牛", "厉害", "关键",
		"太棒", "神了", "绝了", "可惜", "离谱",
	)
}

func isDisbeliefReaction(input string) bool {
	return containsAny(input, "真的假的", "真的吗", "认真的吗", "不会吧", "不是吧", "开玩笑吧")
}

func shouldRealizeUserTurn(intent Intent, decision relationship.Decision) bool {
	if decision.Speech == nil {
		return false
	}
	return intent == IntentSmalltalk || intent == IntentEmotionReaction || intent == IntentPersonalShare || hasCommunicationAct(decision.Actions, relationship.ActRecall) || hasCommunicationAct(decision.Actions, relationship.ActRepair) || hasCommunicationAct(decision.Actions, relationship.ActAsk)
}

func recalledOpenThreadTopic(memories []relationship.RelationshipMemory) string {
	for _, memory := range memories {
		if memory.Kind != relationship.MemoryKindOpenThread {
			continue
		}
		var payload relationship.OpenThreadMemoryPayload
		if json.Unmarshal(memory.Payload, &payload) == nil && strings.TrimSpace(payload.Topic) != "" {
			return strings.TrimSpace(payload.Topic)
		}
	}
	return ""
}

func relationshipMemoryIDsUsedByReply(reply string, decision relationship.Decision) []string {
	if strings.TrimSpace(reply) == "" || !hasCommunicationAct(decision.Actions, relationship.ActRecall) {
		return nil
	}
	used := make([]string, 0, len(decision.Memories))
	for _, memory := range decision.Memories {
		if memory.Kind != relationship.MemoryKindOpenThread {
			continue
		}
		used = append(used, memory.ID)
	}
	return used
}
