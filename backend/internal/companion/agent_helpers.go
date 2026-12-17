package companion

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/relationship"
	"strings"
	"time"
	"unicode"
)

func decisionID(decision *relationship.Decision) string {
	if decision == nil {
		return ""
	}
	return decision.ID
}

func presentationPointer(presentation relationship.PresentationPlan) *relationship.PresentationPlan {
	if presentation == (relationship.PresentationPlan{}) {
		return nil
	}
	value := presentation
	return &value
}

func isPresenceOnlyReply(text string) bool {
	normalized := strings.NewReplacer("，", "", "。", "", "！", "", "？", "", "!", "", "?", "", " ", "").Replace(strings.TrimSpace(text))
	return len([]rune(normalized)) <= 8 && containsAny(normalized, "我在", "在呢", "在呀", "在的", "看着呢")
}

func isPresenceCheck(input string) bool {
	normalized := strings.NewReplacer("，", "", "。", "", "！", "", "？", "", "!", "", "?", "", " ", "").Replace(strings.ToLower(strings.TrimSpace(input)))
	if normalized == "喂" || normalized == "球球" || normalized == "人呢" {
		return true
	}
	return containsAny(normalized, "在吗", "在不在", "还在吗") || isAudioConnectionCheck(normalized)
}

func isAudioConnectionCheck(input string) bool {
	normalized := normalizeConversationText(input)
	if !containsAny(normalized, "听到", "听见", "听得见", "听得到") {
		return false
	}
	return containsAny(normalized, "我说话", "我讲话", "到我", "见我", "到吗", "见吗", "得到吗", "得见吗")
}

func isGreeting(input string) bool {
	normalized := normalizeConversationText(input)
	if !containsAny(normalized,
		"你好", "您好", "嗨", "哈喽", "hello", "hi", "早安", "早上好", "上午好", "中午好", "下午好", "晚上好", "晚安",
	) {
		return false
	}
	return !containsAny(normalized,
		"分析", "解释", "为什么", "怎么", "帮我", "请问", "请你", "能不能", "可以吗", "比赛怎么样", "比分", "进球", "分钟",
	)
}

func greetingReply(input string) string {
	normalized := normalizeConversationText(input)
	switch {
	case containsAny(normalized, "下午好"):
		return "下午好，来了。"
	case containsAny(normalized, "早安", "早上好"):
		return "早上好，来了。"
	case containsAny(normalized, "上午好"):
		return "上午好，来了。"
	case containsAny(normalized, "中午好"):
		return "中午好，来了。"
	case containsAny(normalized, "晚上好"):
		return "晚上好，来了。"
	case containsAny(normalized, "晚安"):
		return "晚安，先休息。"
	default:
		return "嗨，来了。先看球。"
	}
}

func normalizeConversationText(input string) string {
	return strings.NewReplacer(
		"，", "", "。", "", "！", "", "？", "", "!", "", "?", "", " ", "", "\t", "", "\n", "",
	).Replace(strings.ToLower(strings.TrimSpace(input)))
}

func isCompanionStateCompliment(input string) bool {
	normalized := strings.ToLower(strings.TrimSpace(input))
	return containsAny(normalized, "你", "球球") && containsAny(normalized, "精神不错", "状态不错", "看起来不错", "气色不错")
}

func isCompanionDirectedSmalltalk(input string) bool {
	normalized := strings.ToLower(strings.TrimSpace(input))
	if !containsAny(normalized, "你", "球球") {
		return false
	}
	return isCompanionStateCompliment(normalized) || containsAny(normalized,
		"有点意思", "挺有意思", "真有意思", "说你呢", "我是说你", "我说的是你", "我觉得你",
		"你很", "你真", "你挺", "你有点", "你也是", "你才", "夸你",
	)
}

func (a *Agent) recentPhraseHashes(ctx context.Context, matchID, userID string, enabled bool, trace *Trace) []uint64 {
	if !enabled || a == nil || a.tools == nil {
		return nil
	}
	turns, err := a.tools.RecentTurns(ctx, matchID, userID, 12)
	if err != nil {
		return nil
	}
	trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "conversation.read_recent", Args: map[string]string{"matchId": matchID, "userId": userID, "limit": "12", "purpose": "phrase_cooldown"}})
	hashes := make([]uint64, 0, len(turns))
	for _, turn := range turns {
		if turn.Role == "qiuqiu" && strings.TrimSpace(turn.Text) != "" {
			hashes = append(hashes, phraseHash(turn.Text))
		}
	}
	return hashes
}

func phraseHash(text string) uint64 {
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(text)), ""))))
	return hash.Sum64()
}

func realizedSentenceCount(text string) int {
	count := 0
	for _, character := range text {
		switch character {
		case '。', '！', '？', '!', '?':
			count++
		}
	}
	if count == 0 && strings.TrimSpace(text) != "" {
		return 1
	}
	return count
}

func hasCommunicationAct(actions []relationship.CommunicationAct, wanted relationship.CommunicationAct) bool {
	for _, action := range actions {
		if action == wanted {
			return true
		}
	}
	return false
}

func replyPreservesAnchors(reply string, anchors []string) bool {
	reply = strings.TrimSpace(reply)
	if reply == "" {
		return false
	}
	for _, anchor := range anchors {
		if strings.TrimSpace(anchor) == "" {
			continue
		}
		if !strings.Contains(reply, anchor) {
			return false
		}
	}
	return true
}

func compactAnchors(values ...string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func anchorsForEvents(events []matchstate.MatchEvent, ids []string, deterministicReply string) []string {
	if len(events) == 0 {
		return nil
	}
	var anchors []string
	for _, ev := range events {
		if len(ids) > 0 && !containsString(ids, ev.ID) {
			continue
		}
		if strings.Contains(deterministicReply, ev.Description) {
			anchors = append(anchors, ev.Description)
		}
		if strings.Contains(deterministicReply, ev.PlayerName) {
			anchors = append(anchors, ev.PlayerName)
		}
		for _, p := range ev.Participants {
			if strings.Contains(deterministicReply, p.Name) {
				anchors = append(anchors, p.Name)
			}
		}
	}
	return compactAnchors(anchors...)
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func fallbackProactive(ev matchstate.MatchEvent, snapshot matchstate.Snapshot) string {
	switch ev.EventType {
	case "goal":
		if ev.PlayerName != "" {
			return fmt.Sprintf("%s进了！现在%s %d-%d %s。", ev.PlayerName, snapshot.HomeTeam, snapshot.Score.Home, snapshot.Score.Away, snapshot.AwayTeam)
		}
		return fmt.Sprintf("进球了！现在%s %d-%d %s。", snapshot.HomeTeam, snapshot.Score.Home, snapshot.Score.Away, snapshot.AwayTeam)
	case "penalty", "var_check", "big_chance":
		return "这一下很关键，我们先看裁判和双方球员怎么反应。"
	default:
		if ev.Description != "" {
			return ev.Description
		}
		return "场上有新变化，我先陪你盯着。"
	}
}

func participantNames(participants []matchstate.Participant, role string) []string {
	var names []string
	for _, p := range participants {
		if p.Role == role && p.Name != "" {
			names = append(names, p.Name)
		}
	}
	return names
}

var knownPlayerNames = []string{"佩德里", "法比安", "亚马尔", "穆西亚拉", "莫拉塔", "哈弗茨", "菲尔克鲁格", "萨拉赫", "努涅斯", "Pedri", "Musiala", "Salah", "Nunez", "Núñez"}

func inferPlayer(text string) string {
	for _, name := range knownPlayerNames {
		if strings.Contains(text, name) {
			return name
		}
	}
	return ""
}

func eventLabel(eventType string) string {
	switch eventType {
	case "goal":
		return "进球"
	case "shot":
		return "射门"
	case "save":
		return "扑救"
	case "penalty":
		return "点球"
	case "var_check":
		return "VAR"
	default:
		return eventType
	}
}

func displayPeriod(period string) string {
	period = strings.TrimSpace(period)
	switch strings.ToLower(period) {
	case "pre_match":
		return "赛前"
	case "first_half":
		return "上半场"
	case "second_half":
		return "下半场"
	case "halftime", "half_time":
		return "中场"
	case "fulltime", "full_time", "finished":
		return "完场"
	default:
		if period == "" || strings.Contains(period, "_") {
			return "比赛进行中"
		}
		return period
	}
}

func containsAny(text string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

func hasAnyPrefix(text string, prefixes ...string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

func forbidsNewMatchClaims(claims []string) bool {
	for _, claim := range claims {
		if strings.HasPrefix(claim, "new_") {
			return true
		}
	}
	return false
}

func forbidsClaim(claims []string, wanted string) bool {
	for _, claim := range claims {
		if claim == wanted {
			return true
		}
	}
	return false
}

func containsNewKnownPlayer(text, allowedSource string) bool {
	for _, playerName := range knownPlayerNames {
		if strings.Contains(text, playerName) && !strings.Contains(allowedSource, playerName) {
			return true
		}
	}
	return false
}

func containsPersonalInsultLanguage(text string) bool {
	if containsAny(text, "废物", "傻逼", "蠢货") {
		return true
	}
	return containsDelimitedPhrase(text, "垃圾") || containsAny(text, "是个垃圾", "就是垃圾", "这个垃圾")
}

func containsDelimitedPhrase(text, phrase string) bool {
	textRunes := []rune(text)
	phraseRunes := []rune(phrase)
	if len(phraseRunes) == 0 || len(phraseRunes) > len(textRunes) {
		return false
	}
	for start := 0; start <= len(textRunes)-len(phraseRunes); start++ {
		matched := true
		for offset := range phraseRunes {
			if textRunes[start+offset] != phraseRunes[offset] {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		end := start + len(phraseRunes)
		beforeBoundary := start == 0 || isPhraseBoundary(textRunes[start-1])
		afterBoundary := end == len(textRunes) || isPhraseBoundary(textRunes[end])
		if beforeBoundary && afterBoundary {
			return true
		}
	}
	return false
}

func isPhraseBoundary(character rune) bool {
	return unicode.IsSpace(character) || strings.ContainsRune("，。！？、；：,.!?;:（）()“”‘’\"'…—-", character)
}

func traceID(now time.Time) string {
	if now.IsZero() {
		now = time.Now()
	}
	return fmt.Sprintf("trace_%d_%d", now.UnixNano(), traceSequence.Add(1))
}

func stableTraceID(userID, matchID, signalID string) string {
	digest := sha256.Sum256([]byte(strings.TrimSpace(userID) + "\x00" + strings.TrimSpace(matchID) + "\x00" + strings.TrimSpace(signalID)))
	return "trace_" + hex.EncodeToString(digest[:16])
}
