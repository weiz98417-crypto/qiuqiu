package relationship

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"

	"qiuqiu/internal/memoryindex"
)

// RecallConfig controls hybrid relationship memory recall. Zero values are
// normalized to deterministic defaults.
type RecallConfig struct {
	Enabled             bool
	TopK                int
	MaxPerKind          int
	MinScore            float64
	RRFK                int
	VectorWeight        float64
	LexicalWeight       float64
	HalfLifeDays        int
	EpisodeHalfLifeDays int
	LexicalMinScore     float64
	VectorMinScore      float64
}

func DefaultRecallConfig() RecallConfig {
	return RecallConfig{
		Enabled:             true,
		TopK:                3,
		MaxPerKind:          1,
		MinScore:            0.15,
		RRFK:                60,
		VectorWeight:        0.5,
		LexicalWeight:       0.5,
		HalfLifeDays:        30,
		EpisodeHalfLifeDays: 60,
		LexicalMinScore:     0.15,
		VectorMinScore:      0.3,
	}
}

func normalizeRecallConfig(cfg RecallConfig) RecallConfig {
	defaults := DefaultRecallConfig()
	if cfg.TopK <= 0 {
		cfg.TopK = defaults.TopK
	}
	if cfg.MaxPerKind <= 0 {
		cfg.MaxPerKind = defaults.MaxPerKind
	}
	if cfg.MinScore <= 0 {
		cfg.MinScore = defaults.MinScore
	}
	if cfg.RRFK <= 0 {
		cfg.RRFK = defaults.RRFK
	}
	if cfg.VectorWeight <= 0 {
		cfg.VectorWeight = defaults.VectorWeight
	}
	if cfg.LexicalWeight <= 0 {
		cfg.LexicalWeight = defaults.LexicalWeight
	}
	if cfg.HalfLifeDays <= 0 {
		cfg.HalfLifeDays = defaults.HalfLifeDays
	}
	if cfg.EpisodeHalfLifeDays <= 0 {
		cfg.EpisodeHalfLifeDays = cfg.HalfLifeDays * 2
	}
	if cfg.LexicalMinScore <= 0 {
		cfg.LexicalMinScore = defaults.LexicalMinScore
	}
	if cfg.VectorMinScore <= 0 {
		cfg.VectorMinScore = defaults.VectorMinScore
	}
	return cfg
}

// MemoryRecall is the redacted, explainable recall evidence persisted on
// traces. It contains memory IDs/kinds/scores only — never memory text,
// vectors or provider secrets.
type MemoryRecall struct {
	Enabled        bool                     `json:"enabled"`
	Strategy       string                   `json:"strategy,omitempty"`
	Suppressed     bool                     `json:"suppressed,omitempty"`
	SuppressReason string                   `json:"suppressReason,omitempty"`
	Considered     int                      `json:"considered"`
	Candidates     []MemoryRecallCandidate  `json:"candidates,omitempty"`
	Selected       []MemoryRecallCandidate  `json:"selected,omitempty"`
	VectorDegraded bool                     `json:"vectorDegraded"`
	LexicalDegraded bool                    `json:"lexicalDegraded,omitempty"`
	DegradedReason string                   `json:"degradedReason,omitempty"`
}

type MemoryRecallCandidate struct {
	MemoryID     string  `json:"memoryId"`
	Kind         string  `json:"kind"`
	LexicalScore float64 `json:"lexicalScore"`
	VectorScore  float64 `json:"vectorScore,omitempty"`
	LexicalRank  int     `json:"lexicalRank,omitempty"`
	VectorRank   int     `json:"vectorRank,omitempty"`
	RRFScore     float64 `json:"rrfScore"`
	Decay        float64 `json:"decay"`
	CueBoost     float64 `json:"cueBoost,omitempty"`
	FinalScore   float64 `json:"finalScore"`
	Selected     bool    `json:"selected"`
	Reason       string  `json:"reason,omitempty"`
	TrimReason   string  `json:"trimReason,omitempty"`
}

// MemoryRecallIndex is implemented by memoryindex.Service and supplies lexical
// metadata plus optional vector embeddings for recall.
type MemoryRecallIndex interface {
	Lookup(ctx context.Context, userID string) (map[string]memoryindex.Entry, error)
	QueryEmbedding(ctx context.Context, text string) (vector []float32, model string, degradedReason string)
}

// MemoryIndexSync receives the active memory documents after relationship
// writes so the derived index can be refreshed best-effort.
type MemoryIndexSync interface {
	SyncUser(ctx context.Context, userID string, docs []memoryindex.Doc) memoryindex.SyncResult
}

// MemorySearchText builds the deterministic searchable text for a relationship
// memory. It only uses stored fields, never external calls or free generation.
func MemorySearchText(memory RelationshipMemory) string {
	switch memory.Kind {
	case MemoryKindTasteEvidence:
		var payload TasteMemoryPayload
		if json.Unmarshal(memory.Payload, &payload) != nil {
			return ""
		}
		subject := strings.TrimSpace(payload.Subject)
		if subject == "" {
			return ""
		}
		if payload.Direction == "dislike" {
			return "不喜欢 " + subject
		}
		return "偏好 " + subject
	case MemoryKindOpenThread:
		var payload OpenThreadMemoryPayload
		if json.Unmarshal(memory.Payload, &payload) != nil {
			return ""
		}
		return strings.TrimSpace(payload.Topic)
	case MemoryKindSharedMoment:
		var payload SharedMomentMemoryPayload
		if json.Unmarshal(memory.Payload, &payload) != nil {
			return ""
		}
		parts := make([]string, 0, 5)
		for _, value := range []string{payload.Summary, payload.EventType, payload.TeamName, payload.PlayerName} {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				parts = append(parts, trimmed)
			}
		}
		return strings.Join(parts, " ")
	case MemoryKindMatchEpisode:
		var payload MatchEpisodePayload
		if json.Unmarshal(memory.Payload, &payload) != nil {
			return ""
		}
		parts := make([]string, 0, 6)
		for _, value := range []string{payload.Summary, payload.HomeTeam, payload.AwayTeam, payload.Score, payload.Competition} {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				parts = append(parts, trimmed)
			}
		}
		for _, event := range payload.KeyEvents {
			if trimmed := strings.TrimSpace(event.Description); trimmed != "" {
				parts = append(parts, trimmed)
			}
			if trimmed := strings.TrimSpace(event.PlayerName); trimmed != "" {
				parts = append(parts, trimmed)
			}
		}
		for _, moment := range payload.UserMoments {
			if trimmed := strings.TrimSpace(moment); trimmed != "" {
				parts = append(parts, trimmed)
			}
		}
		return strings.Join(parts, " ")
	case MemoryKindBoundary:
		var payload BoundaryMemoryPayload
		if json.Unmarshal(memory.Payload, &payload) != nil {
			return ""
		}
		return strings.TrimSpace(payload.Scope + " " + payload.Rule)
	case MemoryKindProcedure:
		var payload ProcedureMemoryPayload
		if json.Unmarshal(memory.Payload, &payload) != nil {
			return ""
		}
		return strings.TrimSpace(payload.Category + " " + strings.Join(payload.BehaviorChanges, " "))
	default:
		return ""
	}
}

// MemoryIndexDocs converts active, unexpired memories into derived-index docs.
func MemoryIndexDocs(memories []RelationshipMemory, now time.Time) []memoryindex.Doc {
	docs := make([]memoryindex.Doc, 0, len(memories))
	for _, memory := range memories {
		if !memoryIndexable(memory, now) {
			continue
		}
		text := MemorySearchText(memory)
		if strings.TrimSpace(text) == "" {
			continue
		}
		docs = append(docs, memoryindex.Doc{
			MemoryID: memory.ID,
			UserID:   memory.UserID,
			MatchID:  memory.MatchID,
			Kind:     memory.Kind,
			Text:     text,
		})
	}
	return docs
}

func memoryIndexable(memory RelationshipMemory, now time.Time) bool {
	if memory.Status != "active" {
		return false
	}
	if memory.ExpiresAt != nil && !memory.ExpiresAt.After(now) {
		return false
	}
	return true
}

func isRecallCandidateKind(kind string) bool {
	switch kind {
	case MemoryKindTasteEvidence, MemoryKindOpenThread, MemoryKindSharedMoment, MemoryKindMatchEpisode:
		return true
	default:
		return false
	}
}

func (d *Director) shouldRecall(signal Signal, actions []CommunicationAct, cues []UserCue) (bool, string) {
	if signal.Kind != SignalUserTurn || signal.User == nil {
		return false, "not_user_turn"
	}
	factMode := signal.Grounding.FactMode
	if factMode != "" && factMode != FactModeNone {
		return false, "fact_mode_" + string(factMode)
	}
	if len(signal.Grounding.RequiredAnchors) > 0 {
		return false, "required_anchors"
	}
	switch strings.ToLower(strings.TrimSpace(signal.Grounding.Intent)) {
	case "match_fact_claim", "match_status_question", "recent_event_question", "follow_up_question", "player_question":
		return false, "fact_intent"
	case "control_command":
		return false, "control_command"
	case "schedule_question":
		return false, "schedule_intent"
	}
	if hasCue(cues, CueNeedsSilence) {
		return false, "silence"
	}
	if len(actions) == 1 && actions[0] == ActSilence {
		return false, "silence"
	}
	return true, ""
}

type recallScoredCandidate struct {
	memory      *RelationshipMemory
	index       int
	memoryID    string
	kind        string
	lexical     float64
	vector      float64
	lexRank     int
	vecRank     int
	rrf         float64
	decay       float64
	cueBoost    float64
	finalScore  float64
	structured  bool
	reason      string
	trimReason  string
	selected    bool
}

func (d *Director) recallMemories(ctx context.Context, state *StateBundle, signal Signal, actions []CommunicationAct, now time.Time, decisionID string, limit int) ([]RelationshipMemory, *MemoryRecall) {
	if !d.recallConfig.Enabled {
		legacyLimit := limit
		if legacyLimit <= 0 || legacyLimit > 2 {
			legacyLimit = 2
		}
		return selectRelationshipMemoriesLegacy(state, signal, now, decisionID, legacyLimit), &MemoryRecall{
			Enabled:  false,
			Strategy: "legacy_rule",
		}
	}
	if signal.Kind != SignalUserTurn || signal.User == nil {
		return nil, nil
	}
	text := strings.TrimSpace(signal.User.Text)
	cues := mergeUserCues(signal.User.Cues, inferUserCues(text))
	trace := &MemoryRecall{Enabled: true}
	if ok, reason := d.shouldRecall(signal, actions, cues); !ok {
		trace.Suppressed = true
		trace.SuppressReason = reason
		trace.Strategy = "suppressed"
		return nil, trace
	}
	cfg := d.recallConfig
	queryTokens := memoryindex.Tokenize(text)
	explicitCue := hasExplicitRecallCue(text)

	type eligibleMemory struct {
		memory *RelationshipMemory
		index  int
	}
	eligible := make([]eligibleMemory, 0)
	for index := range state.Memories {
		memory := &state.Memories[index]
		if !memoryIndexable(*memory, now) {
			continue
		}
		if memory.UserID != "" && memory.UserID != signal.UserID {
			continue
		}
		if !isRecallCandidateKind(memory.Kind) {
			continue
		}
		if strings.TrimSpace(MemorySearchText(*memory)) == "" {
			continue
		}
		eligible = append(eligible, eligibleMemory{memory: memory, index: index})
	}
	trace.Considered = len(eligible)
	if len(eligible) == 0 {
		trace.Strategy = "hybrid"
		return nil, trace
	}

	entries := make(map[string]memoryindex.Entry)
	needsRepair := false
	if d.recallIndex == nil {
		trace.VectorDegraded = true
		trace.DegradedReason = memoryindex.DegradedReasonEmbeddingNotConfigured
	} else {
		loaded, err := d.recallIndex.Lookup(ctx, signal.UserID)
		if err != nil {
			trace.LexicalDegraded = true
			trace.VectorDegraded = true
			trace.DegradedReason = memoryindex.DegradedReasonIndexUnavailable
			needsRepair = true
		} else {
			entries = loaded
		}
		for _, candidate := range eligible {
			searchText := MemorySearchText(*candidate.memory)
			hash := memoryindex.ContentHash(searchText)
			entry, ok := entries[candidate.memory.ID]
			if !ok || entry.ContentHash != hash || len(entry.SearchTokens) == 0 {
				needsRepair = true
			}
		}
		if needsRepair && d.indexSync != nil {
			docs := make([]memoryindex.Doc, 0, len(state.Memories))
			for _, memory := range state.Memories {
				if !memoryIndexable(memory, now) {
					continue
				}
				searchText := MemorySearchText(memory)
				if strings.TrimSpace(searchText) == "" {
					continue
				}
				docs = append(docs, memoryindex.Doc{
					MemoryID: memory.ID, UserID: memory.UserID, MatchID: memory.MatchID, Kind: memory.Kind, Text: searchText,
				})
			}
			syncResult := d.indexSync.SyncUser(ctx, signal.UserID, docs)
			if len(syncResult.Errors) > 0 {
				trace.LexicalDegraded = true
				trace.VectorDegraded = true
				trace.DegradedReason = memoryindex.DegradedReasonIndexWriteFailed
			}
			if refreshed, loadErr := d.recallIndex.Lookup(ctx, signal.UserID); loadErr == nil {
				entries = refreshed
			} else {
				trace.LexicalDegraded = true
			}
		}
	}

	var queryVector []float32
	queryModel := ""
	if d.recallIndex != nil {
		vector, model, degradedReason := d.recallIndex.QueryEmbedding(ctx, text)
		if degradedReason != "" {
			trace.VectorDegraded = true
			if trace.DegradedReason == "" {
				trace.DegradedReason = degradedReason
			}
		} else if len(vector) > 0 {
			queryVector = vector
			queryModel = model
		}
	}

	scored := make([]*recallScoredCandidate, 0, len(eligible))
	for _, candidate := range eligible {
		memory := candidate.memory
		searchText := MemorySearchText(*memory)
		hash := memoryindex.ContentHash(searchText)
		entry, hasEntry := entries[memory.ID]
		documentTokens := memoryindex.Tokenize(searchText)
		if hasEntry && entry.ContentHash == hash && len(entry.SearchTokens) > 0 {
			documentTokens = entry.SearchTokens
		}
		lexicalScore := memoryindex.LexicalScore(queryTokens, documentTokens)
		vectorScore := 0.0
		vectorUsable := false
		if len(queryVector) > 0 {
			if hasEntry && len(entry.Embedding) > 0 && entry.EmbeddingModel == queryModel && len(entry.Embedding) == len(queryVector) {
				if similarity, ok := memoryindex.Cosine(queryVector, entry.Embedding); ok {
					vectorScore = similarity
					vectorUsable = true
				} else {
					trace.VectorDegraded = true
					if trace.DegradedReason == "" {
						trace.DegradedReason = memoryindex.DegradedReasonEmbeddingInvalid
					}
				}
			} else {
				trace.VectorDegraded = true
				if trace.DegradedReason == "" {
					trace.DegradedReason = "embedding_missing"
				}
			}
		}
		structured, structuredReason := structuredMemoryMatch(*memory, text, cues, explicitCue)
		lexicalQualified := lexicalScore > 0 && lexicalScore >= cfg.LexicalMinScore
		vectorQualified := vectorUsable && vectorScore >= cfg.VectorMinScore
		if !lexicalQualified && !vectorQualified && !structured {
			if lexicalScore > 0 || vectorScore > 0 {
				scored = append(scored, &recallScoredCandidate{
					memory: memory, index: candidate.index, memoryID: memory.ID, kind: memory.Kind,
					lexical: lexicalScore, vector: vectorScore, trimReason: "below_threshold",
				})
			}
			continue
		}
		scored = append(scored, &recallScoredCandidate{
			memory: memory, index: candidate.index, memoryID: memory.ID, kind: memory.Kind,
			lexical: lexicalScore, vector: vectorScore, structured: structured, reason: structuredReason,
		})
	}
	if len(scored) == 0 {
		trace.Strategy = "hybrid"
		return nil, trace
	}

	// Lexical and vector branch rankings.
	lexRanked := make([]*recallScoredCandidate, 0)
	vectorRanked := make([]*recallScoredCandidate, 0)
	for _, candidate := range scored {
		if candidate.structured || candidate.lexical >= cfg.LexicalMinScore {
			if candidate.lexical > 0 {
				lexRanked = append(lexRanked, candidate)
			}
		}
		if candidate.vector > 0 && candidate.vector >= cfg.VectorMinScore {
			vectorRanked = append(vectorRanked, candidate)
		}
	}
	sort.SliceStable(lexRanked, func(i, j int) bool {
		if lexRanked[i].lexical != lexRanked[j].lexical {
			return lexRanked[i].lexical > lexRanked[j].lexical
		}
		return lexRanked[i].memoryID < lexRanked[j].memoryID
	})
	for index, candidate := range lexRanked {
		candidate.lexRank = index + 1
	}
	sort.SliceStable(vectorRanked, func(i, j int) bool {
		if vectorRanked[i].vector != vectorRanked[j].vector {
			return vectorRanked[i].vector > vectorRanked[j].vector
		}
		return vectorRanked[i].memoryID < vectorRanked[j].memoryID
	})
	for index, candidate := range vectorRanked {
		candidate.vecRank = index + 1
	}

	totalWeight := cfg.LexicalWeight + cfg.VectorWeight
	for _, candidate := range scored {
		if candidate.trimReason != "" {
			continue
		}
		fused := 0.0
		if candidate.lexRank > 0 {
			fused += cfg.LexicalWeight / float64(cfg.RRFK+candidate.lexRank)
		}
		if candidate.vecRank > 0 {
			fused += cfg.VectorWeight / float64(cfg.RRFK+candidate.vecRank)
		}
		if fused > 0 && totalWeight > 0 {
			fused = fused * float64(cfg.RRFK+1) / totalWeight
		}
		if candidate.structured && fused < 0.6 {
			fused = 0.6
		}
		candidate.rrf = roundRecallScore(fused)
		candidate.cueBoost = recallCueBoost(*candidate.memory, cues, explicitCue)
		halfLife := float64(cfg.HalfLifeDays)
		if candidate.kind == MemoryKindMatchEpisode && cfg.EpisodeHalfLifeDays > 0 {
			halfLife = float64(cfg.EpisodeHalfLifeDays)
		}
		ageDays := now.Sub(candidate.memory.CreatedAt).Hours() / 24
		if ageDays < 0 {
			ageDays = 0
		}
		decay := 1.0
		if halfLife > 0 {
			decay = math.Exp(-ageDays / halfLife)
		}
		candidate.decay = roundRecallScore(decay)
		candidate.finalScore = roundRecallScore((fused + candidate.cueBoost) * decay)
		branchReason := "rule"
		switch {
		case candidate.lexRank > 0 && candidate.vecRank > 0:
			branchReason = "hybrid"
		case candidate.vecRank > 0:
			branchReason = "vector"
		case candidate.lexRank > 0:
			branchReason = "lexical"
		}
		switch {
		case candidate.reason == "":
			candidate.reason = branchReason
		case branchReason != "rule" && !strings.Contains(candidate.reason, branchReason):
			candidate.reason = candidate.reason + "+" + branchReason
		}
	}

	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].finalScore != scored[j].finalScore {
			return scored[i].finalScore > scored[j].finalScore
		}
		if scored[i].cueBoost != scored[j].cueBoost {
			return scored[i].cueBoost > scored[j].cueBoost
		}
		if scored[i].lexical != scored[j].lexical {
			return scored[i].lexical > scored[j].lexical
		}
		if scored[i].vector != scored[j].vector {
			return scored[i].vector > scored[j].vector
		}
		return scored[i].memoryID < scored[j].memoryID
	})

	topK := cfg.TopK
	if limit > 0 && limit < topK {
		topK = limit
	}
	selected := make([]RelationshipMemory, 0, topK)
	perKind := make(map[string]int)
	for _, candidate := range scored {
		if candidate.trimReason != "" {
			continue
		}
		switch {
		case candidate.finalScore < cfg.MinScore:
			candidate.trimReason = "below_threshold"
		case perKind[candidate.kind] >= cfg.MaxPerKind:
			candidate.trimReason = "quota"
		case len(selected) >= topK:
			candidate.trimReason = "top_k"
		default:
			candidate.selected = true
			perKind[candidate.kind]++
			memory := state.Memories[candidate.index]
			usedAt := now
			memory.LastUsedAt = &usedAt
			if memory.Kind == MemoryKindOpenThread && hasCue(cues, CueOpenThreadReady) {
				memory.PendingDecisionIDs = []string{decisionID}
			}
			state.Memories[candidate.index] = memory
			selected = append(selected, cloneRelationshipMemory(memory))
		}
	}

	trace.Strategy = "hybrid"
	if len(queryVector) == 0 && trace.VectorDegraded {
		trace.Strategy = "hybrid_lexical_fallback"
	}
	for _, candidate := range scored {
		entry := MemoryRecallCandidate{
			MemoryID:     candidate.memoryID,
			Kind:         candidate.kind,
			LexicalScore: candidate.lexical,
			VectorScore:  candidate.vector,
			LexicalRank:  candidate.lexRank,
			VectorRank:   candidate.vecRank,
			RRFScore:     candidate.rrf,
			Decay:        candidate.decay,
			CueBoost:     candidate.cueBoost,
			FinalScore:   candidate.finalScore,
			Selected:     candidate.selected,
			Reason:       candidate.reason,
			TrimReason:   candidate.trimReason,
		}
		trace.Candidates = append(trace.Candidates, entry)
		if candidate.selected {
			trace.Selected = append(trace.Selected, entry)
		}
	}
	return selected, trace
}

func structuredMemoryMatch(memory RelationshipMemory, text string, cues []UserCue, explicitRecallCue bool) (bool, string) {
	switch memory.Kind {
	case MemoryKindTasteEvidence:
		var payload TasteMemoryPayload
		if json.Unmarshal(memory.Payload, &payload) == nil && strings.TrimSpace(payload.Subject) != "" && strings.Contains(text, payload.Subject) {
			return true, "taste_subject"
		}
	case MemoryKindOpenThread:
		if hasCue(cues, CueOpenThreadReady) {
			return true, "open_thread_cue"
		}
	case MemoryKindSharedMoment:
		if hasCue(cues, CueSharedMomentRecalled) {
			return true, "shared_moment_cue"
		}
	case MemoryKindMatchEpisode:
		if hasCue(cues, CueSharedMomentRecalled) || explicitRecallCue {
			return true, "match_episode_cue"
		}
	}
	return false, ""
}

func recallCueBoost(memory RelationshipMemory, cues []UserCue, explicitRecallCue bool) float64 {
	switch memory.Kind {
	case MemoryKindOpenThread:
		if hasCue(cues, CueOpenThreadReady) {
			return 0.35
		}
	case MemoryKindSharedMoment:
		if hasCue(cues, CueSharedMomentRecalled) {
			return 0.35
		}
		if explicitRecallCue {
			return 0.2
		}
	case MemoryKindMatchEpisode:
		if hasCue(cues, CueSharedMomentRecalled) || explicitRecallCue {
			return 0.35
		}
	}
	return 0
}

func hasExplicitRecallCue(text string) bool {
	return containsAnyPhrase(text, "还记得", "记得", "想起", "上次", "那场", "那一场", "回忆", "之前那场")
}

func roundRecallScore(value float64) float64 {
	return math.Round(value*10000) / 10000
}

// selectRelationshipMemoriesLegacy preserves the pre-hybrid deterministic
// rule-based selection used when MEMORY_RECALL_ENABLED=false.
func selectRelationshipMemoriesLegacy(state *StateBundle, signal Signal, now time.Time, decisionID string, limit int) []RelationshipMemory {
	if limit <= 0 || signal.Kind != SignalUserTurn || signal.User == nil {
		return nil
	}
	text := strings.TrimSpace(signal.User.Text)
	cues := mergeUserCues(signal.User.Cues, inferUserCues(text))
	selected := make([]RelationshipMemory, 0, limit)
	for index := range state.Memories {
		memory := &state.Memories[index]
		if memory.Status != "active" || (memory.ExpiresAt != nil && !memory.ExpiresAt.After(now)) {
			continue
		}
		matched := false
		switch memory.Kind {
		case MemoryKindTasteEvidence:
			var payload TasteMemoryPayload
			matched = json.Unmarshal(memory.Payload, &payload) == nil && payload.Subject != "" && strings.Contains(text, payload.Subject)
		case MemoryKindOpenThread:
			matched = hasCue(cues, CueOpenThreadReady)
		case MemoryKindSharedMoment:
			matched = hasCue(cues, CueSharedMomentRecalled)
		}
		if !matched {
			continue
		}
		usedAt := now
		memory.LastUsedAt = &usedAt
		if memory.Kind == MemoryKindOpenThread {
			memory.PendingDecisionIDs = []string{decisionID}
		}
		selected = append(selected, cloneRelationshipMemory(*memory))
		if len(selected) == limit {
			break
		}
	}
	return selected
}
