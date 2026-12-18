package companion

import (
	"context"
	"fmt"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/relationship"
	"strconv"
	"strings"
	"time"
)

func (a *Agent) ResolveScheduleLookup(ctx context.Context, lookup ScheduleLookup) (Response, error) {
	if !lookup.ExpiresAt.IsZero() && !lookup.ExpiresAt.After(time.Now()) {
		return Response{}, ErrScheduleLookupExpired
	}
	searchReader, ok := a.scheduleReader.(ScheduleSearchReader)
	if !ok {
		return Response{}, fmt.Errorf("schedule search reader is unavailable")
	}
	startedAt := time.Now()
	createdAt := startedAt.UTC()
	intent := lookup.Intent
	trace := Trace{
		ID:            stableTraceID(lookup.UserID, lookup.MatchID, "schedule-result:"+lookup.ID),
		LookupID:      lookup.ID,
		ParentTraceID: lookup.ParentTraceID,
		MatchID:       lookup.MatchID,
		UserID:        lookup.UserID,
		Input:         lookup.Query,
		Intent:        IntentSchedule,
		Schedule:      &intent,
		CreatedAt:     createdAt,
	}
	if intent.Scope == ScheduleScopeCurrent || intent.Scope == ScheduleScopeNearby {
		if snapshot, err := a.tools.Snapshot(ctx, lookup.MatchID); err == nil {
			trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "match.read_snapshot", Args: map[string]string{"matchId": lookup.MatchID}})
			if reply, active := activeMatchScheduleReply(snapshot); active {
				trace.Output = reply
				trace.Reason = "schedule_lookup_context_updated"
				trace.LatencyMS = int(time.Since(startedAt).Milliseconds())
				trace.ToolCalls = append(trace.ToolCalls,
					ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{"mode": "deterministic", "source": "schedule_lookup"}},
					ToolCall{Name: "trace.write_decision", Args: map[string]string{"matchId": lookup.MatchID, "traceId": trace.ID}},
				)
				if err := a.tools.WriteTrace(ctx, trace); err != nil {
					return Response{}, err
				}
				if err := a.recordScheduleLookupTurn(ctx, lookup, trace); err != nil {
					return Response{}, err
				}
				return Response{Intent: IntentSchedule, Reply: reply, Trace: trace, Presentation: scheduleLookupPresentation()}, nil
			}
		}
	}

	searchArgs := scheduleSearchToolArgs(lookup.Search)
	result, err := searchReader.Search(ctx, lookup.Search)
	if ctx.Err() != nil {
		return Response{}, ctx.Err()
	}
	if intent.Scope == ScheduleScopeCurrent || intent.Scope == ScheduleScopeNearby {
		if snapshot, snapshotErr := a.tools.Snapshot(ctx, lookup.MatchID); snapshotErr == nil {
			trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "match.read_snapshot", Args: map[string]string{"matchId": lookup.MatchID}})
			if currentReply, active := activeMatchScheduleReply(snapshot); active {
				searchArgs["state"] = "superseded"
				searchArgs["source"] = strings.TrimSpace(result.Source)
				searchArgs["durationMs"] = strconv.Itoa(int(time.Since(startedAt).Milliseconds()))
				trace.ToolCalls = append(trace.ToolCalls,
					ToolCall{Name: "schedule.search", Args: searchArgs},
					ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{"mode": "deterministic", "source": "schedule_lookup"}},
					ToolCall{Name: "trace.write_decision", Args: map[string]string{"matchId": lookup.MatchID, "traceId": trace.ID}},
				)
				trace.Output = currentReply
				trace.Reason = "schedule_lookup_context_updated"
				trace.LatencyMS = int(time.Since(startedAt).Milliseconds())
				if err := a.tools.WriteTrace(ctx, trace); err != nil {
					return Response{}, err
				}
				if err := a.recordScheduleLookupTurn(ctx, lookup, trace); err != nil {
					return Response{}, err
				}
				return Response{Intent: IntentSchedule, Reply: currentReply, Trace: trace, Presentation: scheduleLookupPresentation()}, nil
			}
		}
	}
	reply := ""
	if err != nil {
		trace.Error = strings.TrimSpace(err.Error())
		trace.Reason = "schedule_lookup_unavailable"
		reply = "赛程源这次没接上，我不先乱报。"
		searchArgs["state"] = "failed"
	} else {
		reply = formatScheduleSearchResult(result, intent.Scope)
		trace.Reason = "schedule_lookup_result"
		searchArgs["state"] = "completed"
		searchArgs["source"] = strings.TrimSpace(result.Source)
		searchArgs["freshness"] = strings.TrimSpace(result.Freshness)
		searchArgs["fixtureCount"] = strconv.Itoa(len(result.Fixtures))
		if !result.FetchedAt.IsZero() {
			searchArgs["fetchedAt"] = result.FetchedAt.UTC().Format(time.RFC3339)
		}
	}
	searchArgs["durationMs"] = strconv.Itoa(int(time.Since(startedAt).Milliseconds()))
	trace.ToolCalls = append(trace.ToolCalls,
		ToolCall{Name: "schedule.search", Args: searchArgs},
		ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{"mode": "deterministic", "source": "schedule_lookup"}},
		ToolCall{Name: "trace.write_decision", Args: map[string]string{"matchId": lookup.MatchID, "traceId": trace.ID}},
	)
	trace.Output = reply
	trace.LatencyMS = int(time.Since(startedAt).Milliseconds())
	if err := a.tools.WriteTrace(ctx, trace); err != nil {
		return Response{}, err
	}
	if err := a.recordScheduleLookupTurn(ctx, lookup, trace); err != nil {
		return Response{}, err
	}
	return Response{Intent: IntentSchedule, Reply: reply, Trace: trace, Presentation: scheduleLookupPresentation()}, nil
}

func scheduleLookupAcknowledgement(scope ScheduleScope) string {
	switch scope {
	case ScheduleScopeToday:
		return "我去找找今天的比赛，找到后告诉你。"
	case ScheduleScopeTomorrow:
		return "我去找找明天的比赛，找到后告诉你。"
	default:
		return "我去找找今天和明天的比赛，找到后告诉你。"
	}
}

func scheduleLookupPresentation() relationship.PresentationPlan {
	return relationship.PresentationFor(relationship.PresentationInput{
		Purpose: "schedule_lookup",
		Actions: []relationship.CommunicationAct{relationship.ActAcknowledge},
		Signal:  relationship.Signal{Kind: relationship.SignalUserTurn, User: &relationship.UserSignal{Text: "在吗"}},
	})
}

func isScheduleQuestion(text string) bool {
	normalized := normalizeConversationText(text)
	if containsAny(normalized, "比分", "进球", "分钟", "赛况", "球员", "比赛怎么样", "比赛什么情况", "比赛现在什么情况", "现在什么情况") {
		return false
	}
	footballTopic := containsAny(normalized, "比赛", "球赛", "赛程", "对阵", "足球", "有球", "什么球", "啥球", "哪些球")
	questionAct := containsAny(normalized, "有", "什么", "哪些", "哪场", "哪几场", "安排", "踢", "开赛")
	return footballTopic && questionAct
}

func ClassifyScheduleIntent(text string) ScheduleIntent {
	normalized := normalizeConversationText(text)
	scope := ScheduleScopeNearby
	switch {
	case containsAny(normalized, "明天", "明日"):
		scope = ScheduleScopeTomorrow
	case containsAny(normalized, "今天", "今日", "今晚"):
		scope = ScheduleScopeToday
	case containsAny(normalized, "现在", "当前", "正在"):
		scope = ScheduleScopeCurrent
	}
	return ScheduleIntent{
		Topic:      "football_schedule",
		Action:     "query",
		Scope:      scope,
		Confidence: 0.9,
	}
}

func BuildScheduleSearchRequest(intent ScheduleIntent, now time.Time, timezone string) ScheduleSearchRequest {
	location := scheduleLocation(now, timezone)
	if now.IsZero() {
		now = time.Now()
	}
	localNow := now.In(location)
	start := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, location)
	switch intent.Scope {
	case ScheduleScopeTomorrow:
		start = start.AddDate(0, 0, 1)
	case ScheduleScopeNearby:
		return ScheduleSearchRequest{
			From:        start,
			To:          start.AddDate(0, 0, 2),
			Timezone:    location.String(),
			Competition: intent.Competition,
		}
	}
	return ScheduleSearchRequest{
		From:        start,
		To:          start.AddDate(0, 0, 1),
		Timezone:    location.String(),
		Competition: intent.Competition,
	}
}

func scheduleLocation(now time.Time, timezone string) *time.Location {
	if name := strings.TrimSpace(timezone); name != "" {
		if location, err := time.LoadLocation(name); err == nil {
			return location
		}
		normalized := strings.ToUpper(name)
		if strings.HasPrefix(normalized, "UTC") {
			if parsed, err := time.Parse("Z07:00", strings.TrimPrefix(normalized, "UTC")); err == nil {
				_, offsetSeconds := parsed.Zone()
				return time.FixedZone(normalized, offsetSeconds)
			}
		}
	}
	if now.Location() != nil {
		return now.Location()
	}
	return time.UTC
}

func scheduleSearchToolArgs(request ScheduleSearchRequest) map[string]string {
	return map[string]string{
		"from":     request.From.Format(time.RFC3339),
		"to":       request.To.Format(time.RFC3339),
		"timezone": request.Timezone,
	}
}

func isSimpleSocialTurn(text string) bool {
	normalized := normalizeConversationText(text)
	if normalized == "" || containsAny(strings.ToLower(strings.TrimSpace(text)),
		"吗", "么", "是不是", "为什么", "怎么", "什么", "哪", "多少", "?", "？",
	) {
		return false
	}
	for _, exact := range []string{
		"好", "好的", "好呀", "好啊", "好吧", "行", "行吧", "嗯", "嗯嗯", "收到", "谢谢", "谢了", "多谢",
		"继续", "接着", "你说", "看球", "累", "困", "难受", "烦", "不舒服", "开心", "高兴", "爽", "兴奋",
	} {
		if normalized == exact {
			return true
		}
	}
	return hasAnyPrefix(normalized,
		"谢谢", "谢了", "多谢", "继续", "接着", "先看", "看球", "收到", "辛苦", "你说",
		"陪我看", "陪我聊", "一起看", "接着看", "继续看", "累", "困", "难受", "烦", "不舒服",
		"开心", "高兴", "爽", "兴奋",
	)
}

func isNonLiteralMatchAside(text string) bool {
	return isNonLiteralMatchTalk(text) && (scoreClaimPattern.FindStringSubmatch(text) != nil || containsAny(text,
		"进球了", "破门了", "得分了", "进啦", "进咯", "进喽", "球进了",
	))
}

func formatTodaySchedule(fixtures []ScheduleMatch) string {
	if len(fixtures) == 0 {
		return "我这边查到今天暂时没有赛程。"
	}
	pairs := make([]string, 0, minInt(len(fixtures), 5))
	for _, fixture := range fixtures {
		home := strings.TrimSpace(fixture.HomeTeam)
		away := strings.TrimSpace(fixture.AwayTeam)
		if home == "" || away == "" {
			continue
		}
		pairs = append(pairs, home+"对"+away)
		if len(pairs) >= 5 {
			break
		}
	}
	if len(pairs) == 0 {
		return "我这边查到今天暂时没有赛程。"
	}
	return "今天有：" + strings.Join(pairs, "、") + "。"
}

func formatScheduleSearchResult(result ScheduleSearchResult, scope ScheduleScope) string {
	if scheduleFreshnessUnreliable(result.Freshness) {
		return "赛程数据现在有延迟或冲突，我先不拿它当准确信息报给你。"
	}
	if len(result.Fixtures) == 0 {
		if scope == ScheduleScopeNearby {
			return "我查到今天和明天暂时没有可靠的赛程。"
		}
		return "我查到这个时间段暂时没有可靠的赛程。"
	}
	pairs := make([]string, 0, minInt(len(result.Fixtures), 5))
	for _, fixture := range result.Fixtures {
		if scheduleFreshnessUnreliable(fixture.Freshness) {
			continue
		}
		home := strings.TrimSpace(fixture.HomeTeam)
		away := strings.TrimSpace(fixture.AwayTeam)
		if home == "" || away == "" {
			continue
		}
		label := home + "对" + away
		details := make([]string, 0, 3)
		if competition := strings.TrimSpace(fixture.Competition); competition != "" {
			details = append(details, competition)
		}
		if !fixture.KickoffAt.IsZero() {
			details = append(details, fixture.KickoffAt.Format("15:04")+"开球")
		}
		if status := scheduleStatusLabel(fixture.Status); status != "" {
			details = append(details, status)
		}
		if len(details) > 0 {
			label += "（" + strings.Join(details, "，") + "）"
		}
		if fixture.HomeScore != nil && fixture.AwayScore != nil {
			label += fmt.Sprintf(" %d-%d", *fixture.HomeScore, *fixture.AwayScore)
		}
		pairs = append(pairs, label)
		if len(pairs) >= 5 {
			break
		}
	}
	if len(pairs) == 0 {
		return "我查到这个时间段暂时没有可靠的赛程。"
	}
	label := "这个时间段"
	switch scope {
	case ScheduleScopeToday:
		label = "今天"
	case ScheduleScopeTomorrow:
		label = "明天"
	case ScheduleScopeNearby:
		label = "今天和明天"
	}
	reply := label + "有：" + strings.Join(pairs, "、") + "。"
	source := strings.TrimSpace(result.Source)
	if source == "" {
		for _, fixture := range result.Fixtures {
			if source = strings.TrimSpace(fixture.Source); source != "" {
				break
			}
		}
	}
	metadata := make([]string, 0, 2)
	if source != "" {
		metadata = append(metadata, "来源："+source)
	}
	if freshness := scheduleFreshnessLabel(result.Freshness); freshness != "" {
		metadata = append(metadata, freshness)
	}
	if len(metadata) > 0 {
		reply += strings.Join(metadata, "，") + "。"
	}
	return reply
}

func scheduleFreshnessUnreliable(freshness string) bool {
	switch strings.ToLower(strings.TrimSpace(freshness)) {
	case "stale", "conflict", "conflicted", "unreliable", "error":
		return true
	default:
		return false
	}
}

func scheduleFreshnessLabel(freshness string) string {
	switch strings.ToLower(strings.TrimSpace(freshness)) {
	case "fresh":
		return "数据刚刚更新"
	case "cached":
		return "缓存数据"
	default:
		return ""
	}
}

func scheduleStatusLabel(status string) string {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "", "NS", "TBD", "SCHEDULED":
		return ""
	case "FT", "AET", "PEN", "FINISHED":
		return "已结束"
	case "CANC", "PST", "CANCELED", "POSTPONED":
		return "已调整"
	default:
		return "进行中"
	}
}

func activeMatchScheduleReply(snapshot matchstate.Snapshot) (string, bool) {
	integrity := strings.ToLower(strings.TrimSpace(snapshot.Integrity.Status))
	if integrity != "" && integrity != "ok" {
		return "", false
	}
	homeTeam := strings.TrimSpace(snapshot.HomeTeam)
	awayTeam := strings.TrimSpace(snapshot.AwayTeam)
	if homeTeam == "" || awayTeam == "" {
		return "", false
	}
	period := strings.TrimSpace(snapshot.Period)
	if period == "" {
		period = strings.TrimSpace(snapshot.MatchClock.Period)
	}
	switch strings.ToLower(period) {
	case "", "pre_match", "fulltime", "full_time", "finished":
		return "", false
	}
	matchLabel := homeTeam + "对" + awayTeam
	if competition := strings.TrimSpace(snapshot.Competition); competition != "" {
		matchLabel += "的" + competition
	}
	return fmt.Sprintf("现在正在看%s，%s %d-%d %s，时间在%s %s。",
		matchLabel,
		homeTeam,
		snapshot.Score.Home,
		snapshot.Score.Away,
		awayTeam,
		displayPeriod(period),
		snapshot.Clock,
	), true
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
