package relationship

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

func applyRelationshipMemory(state *StateBundle, signal Signal, now time.Time, episodeTTL time.Duration) []string {
	if signal.Kind == SignalDeliveryResult && signal.Delivery != nil {
		return applyRelationshipMemoryDelivery(state, *signal.Delivery)
	}
	if signal.Kind == SignalMatchEvent {
		return applyRelationshipMatchMemory(state, signal, now, episodeTTL)
	}
	if signal.Kind != SignalUserTurn || signal.User == nil {
		return nil
	}
	reasons := make([]string, 0, 3)
	if subject, direction, ok := explicitTastePreference(signal.User.Text); ok {
		payload, err := json.Marshal(TasteMemoryPayload{Subject: subject, Direction: direction})
		if err == nil {
			memory := newRelationshipMemory(signal, MemoryKindTasteEvidence, subject, payload, now)
			upsertRelationshipMemory(&state.Memories, memory)
			upsertTastePreference(&state.Relationship.Taste.StylePreferences, subject, direction, fallbackMemorySource(signal), now)
			reasons = append(reasons, "explicit_taste_memory_recorded")
		}
	}
	if topic, ok := explicitOpenThreadTopic(signal.User.Text); ok {
		payload, err := json.Marshal(OpenThreadMemoryPayload{Topic: topic})
		if err == nil {
			memory := newRelationshipMemory(signal, MemoryKindOpenThread, topic, payload, now)
			expiresAt := now.Add(14 * 24 * time.Hour)
			memory.ExpiresAt = &expiresAt
			upsertRelationshipMemory(&state.Memories, memory)
			reasons = append(reasons, "open_thread_memory_recorded")
		}
	}
	cues := mergeUserCues(signal.User.Cues, inferUserCues(strings.TrimSpace(signal.User.Text)))
	if hasCue(cues, CueBanterDenied) && state.Relationship.Repair.TriggerSignalID == signal.ID {
		scope := firstCueScope(cues, CueBanterDenied)
		if scope == "" {
			scope = "all"
		}
		boundaryScope := "banter:" + scope
		if !hasBoundary(state.Relationship.Boundaries, boundaryScope, "denied") {
			state.Relationship.Boundaries = append(state.Relationship.Boundaries, UserBoundary{
				ID:    relationshipMemoryID(signal.UserID, MemoryKindBoundary, boundaryScope),
				Scope: boundaryScope, Rule: "denied", Explicit: true,
				SourceSignalID: signal.ID, SourceTraceID: fallbackMemorySource(signal), CreatedAt: now,
			})
		}
	}
	for index := range state.Relationship.Boundaries {
		boundary := &state.Relationship.Boundaries[index]
		if boundary.SourceSignalID != signal.ID {
			continue
		}
		if boundary.SourceTraceID == "" {
			boundary.SourceTraceID = fallbackMemorySource(signal)
		}
		payload, err := json.Marshal(BoundaryMemoryPayload{Scope: boundary.Scope, Rule: boundary.Rule})
		if err != nil {
			continue
		}
		memory := newRelationshipMemory(signal, MemoryKindBoundary, boundary.Scope+"="+boundary.Rule, payload, now)
		if !hasRelationshipMemory(state.Memories, memory.ID) {
			state.Relationship.Evidence.ExplicitBoundaries++
		}
		upsertRelationshipMemory(&state.Memories, memory)
		reasons = append(reasons, "boundary_memory_recorded")
	}
	if state.Relationship.Repair.Active && state.Relationship.Repair.TriggerSignalID == signal.ID {
		payload, err := json.Marshal(ProcedureMemoryPayload{
			Category: state.Relationship.Repair.Category, BehaviorChanges: append([]string(nil), state.Relationship.Repair.BehaviorChanges...),
		})
		if err == nil {
			upsertRelationshipMemory(&state.Memories, newRelationshipMemory(signal, MemoryKindProcedure, state.Relationship.Repair.Category, payload, now))
			reasons = append(reasons, "repair_procedure_memory_recorded")
		}
	}
	return reasons
}

func applyRelationshipMemoryDelivery(state *StateBundle, delivery DeliverySignal) []string {
	decisionID := strings.TrimSpace(delivery.DecisionID)
	if decisionID == "" {
		return nil
	}
	reasons := make([]string, 0, 1)
	for index := range state.Memories {
		memory := &state.Memories[index]
		if memory.Kind != MemoryKindOpenThread || memory.Status != "active" || !containsString(memory.PendingDecisionIDs, decisionID) {
			continue
		}
		memory.PendingDecisionIDs = removeString(memory.PendingDecisionIDs, decisionID)
		if (delivery.State == "text_delivered" || delivery.State == "ok") && containsString(delivery.UsedMemoryIDs, memory.ID) {
			memory.Status = "resolved"
			memory.PendingDecisionIDs = nil
			reasons = append(reasons, "delivered_open_thread_resolved")
		} else {
			reasons = append(reasons, "open_thread_delivery_pending_cleared")
		}
	}
	return reasons
}

func applyRelationshipMatchMemory(state *StateBundle, signal Signal, now time.Time, episodeTTL time.Duration) []string {
	reasons := make([]string, 0, 4)
	if signal.Episode != nil {
		reasons = append(reasons, applyMatchEpisodeMemory(state, signal, now, episodeTTL)...)
	}
	if signal.Match == nil {
		return reasons
	}
	if signal.Match.EpisodeOnly {
		reasons = append(reasons, applyMatchEpisodeRevocation(state, signal, now)...)
		return reasons
	}
	reasons = append(reasons, applySharedMomentMemory(state, signal, now)...)
	reasons = append(reasons, applyMatchEpisodeRevocation(state, signal, now)...)
	return reasons
}

func applyMatchEpisodeMemory(state *StateBundle, signal Signal, now time.Time, episodeTTL time.Duration) []string {
	input := signal.Episode
	if input == nil {
		return nil
	}
	phase := normalizeEpisodePhase(input.Phase)
	if phase == "" {
		return nil
	}
	matchID := strings.TrimSpace(input.MatchID)
	if matchID == "" {
		matchID = strings.TrimSpace(signal.MatchID)
	}
	if matchID == "" {
		return nil
	}
	keyEvents := make([]MatchEpisodeEvent, 0, len(input.KeyEvents))
	for _, event := range input.KeyEvents {
		event.EventType = strings.TrimSpace(event.EventType)
		if event.EventType == "" || isEpisodePhaseEventType(event.EventType) {
			continue
		}
		keyEvents = append(keyEvents, event)
		if len(keyEvents) == 6 {
			break
		}
	}
	userMoments := make([]string, 0, 2)
	for _, moment := range input.UserMoments {
		if trimmed := strings.TrimSpace(moment); trimmed != "" {
			userMoments = append(userMoments, trimmed)
		}
		if len(userMoments) == 2 {
			break
		}
	}
	if len(userMoments) == 0 {
		userMoments = explicitUserMomentsForMatch(state, signal.UserID, matchID)
	}
	payload := MatchEpisodePayload{
		MatchID:      matchID,
		Phase:        phase,
		HomeTeam:     strings.TrimSpace(input.HomeTeam),
		AwayTeam:     strings.TrimSpace(input.AwayTeam),
		Score:        strings.TrimSpace(input.Score),
		Competition:  strings.TrimSpace(input.Competition),
		KeyEvents:    keyEvents,
		UserMoments:  userMoments,
		FactRevision: strings.TrimSpace(input.FactRevision),
	}
	payload.Summary = BuildMatchEpisodeSummary(phase, payload.HomeTeam, payload.AwayTeam, payload.Score, payload.KeyEvents, payload.UserMoments)
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	if episodeTTL <= 0 {
		episodeTTL = 90 * 24 * time.Hour
	}
	expiresAt := now.Add(episodeTTL)
	memory := RelationshipMemory{
		ID:            relationshipMemoryID(signal.UserID, MemoryKindMatchEpisode, matchID+"|"+phase),
		UserID:        signal.UserID,
		MatchID:       matchID,
		Kind:          MemoryKindMatchEpisode,
		Payload:       encoded,
		Confidence:    1,
		SourceTraceID: fallbackMemorySource(signal),
		Status:        "active",
		CreatedAt:     now,
		ExpiresAt:     &expiresAt,
	}
	upsertRelationshipMemory(&state.Memories, memory)
	return []string{"match_episode_memory_recorded"}
}

func applyMatchEpisodeRevocation(state *StateBundle, signal Signal, now time.Time) []string {
	match := signal.Match
	if match == nil {
		return nil
	}
	targetEvent := strings.TrimSpace(match.RevisionOf)
	if targetEvent == "" {
		switch {
		case strings.EqualFold(strings.TrimSpace(match.FactStatus), "revoked"),
			strings.EqualFold(strings.TrimSpace(match.EventType), "goal_cancelled"),
			strings.EqualFold(strings.TrimSpace(match.EventType), "score_correction"):
			targetEvent = strings.TrimSpace(match.EventID)
		}
	}
	factID := strings.TrimSpace(match.FactID)
	if targetEvent == "" && factID == "" {
		return nil
	}
	reasons := make([]string, 0, 1)
	for index := range state.Memories {
		memory := &state.Memories[index]
		if memory.Kind != MemoryKindMatchEpisode || memory.Status != "active" {
			continue
		}
		if memory.MatchID != "" && signal.MatchID != "" && memory.MatchID != signal.MatchID {
			continue
		}
		var payload MatchEpisodePayload
		if json.Unmarshal(memory.Payload, &payload) != nil || len(payload.KeyEvents) == 0 {
			continue
		}
		kept := make([]MatchEpisodeEvent, 0, len(payload.KeyEvents))
		removed := false
		for _, event := range payload.KeyEvents {
			if episodeEventMatches(event, targetEvent, factID) {
				removed = true
				continue
			}
			kept = append(kept, event)
		}
		if !removed {
			continue
		}
		payload.KeyEvents = kept
		payload.Summary = BuildMatchEpisodeSummary(payload.Phase, payload.HomeTeam, payload.AwayTeam, payload.Score, kept, payload.UserMoments)
		if strings.TrimSpace(signal.FactRevision) != "" {
			payload.FactRevision = strings.TrimSpace(signal.FactRevision)
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			continue
		}
		memory.Payload = encoded
		reasons = append(reasons, "match_episode_event_revoked")
	}
	return reasons
}

func episodeEventMatches(event MatchEpisodeEvent, targetEvent, factID string) bool {
	if targetEvent != "" && (event.EventID == targetEvent || event.FactID == targetEvent) {
		return true
	}
	if factID != "" && (event.FactID == factID || event.EventID == factID) {
		return true
	}
	return false
}

func explicitUserMomentsForMatch(state *StateBundle, userID, matchID string) []string {
	moments := make([]string, 0, 2)
	for _, memory := range state.Memories {
		if memory.Status != "active" || memory.UserID != userID || memory.MatchID != matchID {
			continue
		}
		switch memory.Kind {
		case MemoryKindOpenThread:
			var payload OpenThreadMemoryPayload
			if json.Unmarshal(memory.Payload, &payload) == nil && strings.TrimSpace(payload.Topic) != "" {
				moments = append(moments, strings.TrimSpace(payload.Topic))
			}
		case MemoryKindTasteEvidence:
			var payload TasteMemoryPayload
			if json.Unmarshal(memory.Payload, &payload) == nil && strings.TrimSpace(payload.Subject) != "" {
				moments = append(moments, strings.TrimSpace(payload.Subject))
			}
		}
		if len(moments) == 2 {
			break
		}
	}
	return moments
}

func normalizeEpisodePhase(phase string) string {
	switch strings.ToLower(strings.TrimSpace(strings.ReplaceAll(phase, "-", "_"))) {
	case "halftime", "half_time":
		return "halftime"
	case "fulltime", "full_time", "finished", "match_end":
		return "fulltime"
	default:
		return ""
	}
}

func isEpisodePhaseEventType(eventType string) bool {
	switch strings.ToLower(strings.TrimSpace(eventType)) {
	case "halftime", "half_time", "fulltime", "full_time", "finished", "match_end", "operator_note":
		return true
	default:
		return false
	}
}

// BuildMatchEpisodeSummary renders a deterministic summary from explicit fields
// only. It never calls a model and never invents events.
func BuildMatchEpisodeSummary(phase, homeTeam, awayTeam, score string, keyEvents []MatchEpisodeEvent, userMoments []string) string {
	homeTeam = strings.TrimSpace(homeTeam)
	awayTeam = strings.TrimSpace(awayTeam)
	score = strings.TrimSpace(score)
	fixture := "这场比赛"
	switch {
	case homeTeam != "" && awayTeam != "" && score != "":
		fixture = homeTeam + " " + score + " " + awayTeam
	case homeTeam != "" && awayTeam != "":
		fixture = homeTeam + "对" + awayTeam
	case homeTeam != "":
		fixture = homeTeam
	case awayTeam != "":
		fixture = awayTeam
	}
	phaseLabel := "半场结束"
	if normalizeEpisodePhase(phase) == "fulltime" {
		phaseLabel = "全场结束"
	}
	parts := []string{"和你看的" + fixture, phaseLabel}
	for _, event := range keyEvents {
		if text := matchEpisodeEventText(event); text != "" {
			parts = append(parts, text)
		}
	}
	moments := make([]string, 0, len(userMoments))
	for _, moment := range userMoments {
		if trimmed := strings.TrimSpace(moment); trimmed != "" {
			moments = append(moments, trimmed)
		}
	}
	if len(moments) > 0 {
		parts = append(parts, "你提过"+strings.Join(moments, "、"))
	}
	return strings.Join(parts, "，")
}

func matchEpisodeEventText(event MatchEpisodeEvent) string {
	if description := strings.TrimSpace(event.Description); description != "" {
		return description
	}
	label := ""
	switch strings.ToLower(strings.TrimSpace(event.EventType)) {
	case "goal":
		label = "进球"
	case "penalty":
		label = "点球破门"
	case "penalty_awarded":
		label = "获得点球"
	case "red_card":
		label = "红牌"
	case "yellow_card":
		label = "黄牌"
	case "var_result", "var_check":
		label = "VAR介入"
	case "goal_cancelled":
		label = "进球被取消"
	case "score_correction":
		label = "比分更正"
	default:
		label = strings.TrimSpace(event.EventType)
	}
	subject := strings.TrimSpace(event.PlayerName)
	if subject == "" {
		subject = strings.TrimSpace(event.TeamName)
	}
	if subject != "" && label != "" {
		return subject + label
	}
	return label
}

func applySharedMomentMemory(state *StateBundle, signal Signal, now time.Time) []string {
	match := signal.Match
	if match == nil || !match.Confirmed || !match.Critical || match.Intensity < 4 || strings.TrimSpace(match.EventID) == "" {
		return nil
	}
	reasons := make([]string, 0, 2)
	if match.RevisionOf != "" {
		for index := range state.Memories {
			memory := &state.Memories[index]
			if memory.Kind != MemoryKindSharedMoment || memory.Status != "active" {
				continue
			}
			var payload SharedMomentMemoryPayload
			if json.Unmarshal(memory.Payload, &payload) == nil && payload.EventID == match.RevisionOf {
				memory.Status = "revoked"
				reasons = append(reasons, "superseded_shared_moment_revoked")
			}
		}
	}
	summary := strings.TrimSpace(match.Description)
	if summary == "" {
		summary = match.EventType
	}
	payload, err := json.Marshal(SharedMomentMemoryPayload{
		EventID: match.EventID, EventType: match.EventType, Summary: summary,
		TeamName: match.TeamName, PlayerName: match.PlayerName, RevisionOf: match.RevisionOf,
	})
	if err != nil {
		return reasons
	}
	memory := newRelationshipMemory(signal, MemoryKindSharedMoment, match.EventID, payload, now)
	upsertRelationshipMemory(&state.Memories, memory)
	return append(reasons, "shared_moment_memory_recorded")
}

func explicitTastePreference(text string) (string, string, bool) {
	text = strings.TrimSpace(text)
	for _, candidate := range []struct {
		prefix    string
		direction string
	}{
		{prefix: "我不喜欢", direction: "dislike"},
		{prefix: "我更吃", direction: "like"},
		{prefix: "我喜欢", direction: "like"},
		{prefix: "我支持", direction: "like"},
	} {
		position := strings.Index(text, candidate.prefix)
		if position < 0 {
			continue
		}
		subject := normalizeTasteSubject(text[position+len(candidate.prefix):])
		if subject != "" {
			return subject, candidate.direction, true
		}
	}
	return "", "", false
}

func normalizeTasteSubject(subject string) string {
	subject = strings.Trim(strings.TrimSpace(subject), "，。！？、,.!?;；：: ")
	for _, suffix := range []string{"这一套", "这套", "这种踢法", "的踢法", "一点"} {
		subject = strings.TrimSuffix(subject, suffix)
	}
	return strings.TrimSpace(subject)
}

func explicitOpenThreadTopic(text string) (string, bool) {
	text = strings.TrimSpace(text)
	for _, marker := range []string{"下场接着聊", "下次接着聊", "回头再说", "下半场再聊", "赛后再聊"} {
		position := strings.Index(text, marker)
		if position < 0 {
			continue
		}
		topic := strings.Trim(strings.TrimSpace(text[:position]), "，。！？、,.!?;；：: ")
		if topic != "" {
			return topic, true
		}
	}
	return "", false
}

func upsertRelationshipMemory(memories *[]RelationshipMemory, candidate RelationshipMemory) {
	for index := range *memories {
		if (*memories)[index].ID != candidate.ID {
			continue
		}
		candidate.CreatedAt = (*memories)[index].CreatedAt
		candidate.LastUsedAt = (*memories)[index].LastUsedAt
		*memories = append((*memories)[:index], (*memories)[index+1:]...)
		break
	}
	*memories = append([]RelationshipMemory{candidate}, *memories...)
}

func hasRelationshipMemory(memories []RelationshipMemory, id string) bool {
	for _, memory := range memories {
		if memory.ID == id {
			return true
		}
	}
	return false
}

func upsertTastePreference(preferences *[]TastePreference, subject, direction, evidenceRef string, now time.Time) {
	for index := range *preferences {
		if (*preferences)[index].Subject != subject {
			continue
		}
		preference := &(*preferences)[index]
		preference.Direction = direction
		preference.Confidence = 1
		preference.LastUpdatedAt = now
		if !containsString(preference.EvidenceRefs, evidenceRef) {
			preference.EvidenceRefs = append(preference.EvidenceRefs, evidenceRef)
		}
		return
	}
	*preferences = append(*preferences, TastePreference{
		Subject: subject, Direction: direction, Confidence: 1,
		EvidenceRefs: []string{evidenceRef}, LastUpdatedAt: now,
	})
}

func newRelationshipMemory(signal Signal, kind, subject string, payload []byte, now time.Time) RelationshipMemory {
	return RelationshipMemory{
		ID: relationshipMemoryID(signal.UserID, kind, subject), UserID: signal.UserID, MatchID: signal.MatchID,
		Kind: kind, Payload: payload, Confidence: 1, SourceTraceID: fallbackMemorySource(signal), Status: "active", CreatedAt: now,
	}
}

func firstCueScope(cues []UserCue, kind UserCueKind) string {
	for _, cue := range cues {
		if cue.Kind == kind {
			return strings.TrimSpace(cue.Scope)
		}
	}
	return ""
}

func relationshipMemoryID(userID, kind, subject string) string {
	digest := sha256.Sum256([]byte(strings.TrimSpace(userID) + "\x00" + kind + "\x00" + strings.TrimSpace(subject)))
	return "memory_" + hex.EncodeToString(digest[:12])
}

func fallbackMemorySource(signal Signal) string {
	if strings.TrimSpace(signal.TraceID) != "" {
		return strings.TrimSpace(signal.TraceID)
	}
	return signal.ID
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func removeString(values []string, unwanted string) []string {
	kept := values[:0]
	for _, value := range values {
		if value != unwanted {
			kept = append(kept, value)
		}
	}
	return kept
}
