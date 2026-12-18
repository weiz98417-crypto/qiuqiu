package evals

import (
	"time"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/relationship"
)

const (
	SchemaVersion       = "2026-12"
	LegacySchemaVersion = "2026-07"
)

type Case struct {
	Version        string                 `json:"version"`
	ID             string                 `json:"id"`
	Suite          string                 `json:"suite"`
	Domain         string                 `json:"domain,omitempty"`
	Priority       string                 `json:"priority,omitempty"`
	Owner          string                 `json:"owner,omitempty"`
	Trials         int                    `json:"trials,omitempty"`
	Tags           []string               `json:"tags,omitempty"`
	Summary        string                 `json:"summary"`
	Config         matchstate.MatchConfig `json:"config"`
	Realizer       *RealizerFixture       `json:"realizer,omitempty"`
	Preferences    *PreferencesFixture    `json:"preferences,omitempty"`
	VoiceStreaming *VoiceStreamingFixture `json:"voiceStreaming,omitempty"`
	MemoryControl  *MemoryControlFixture  `json:"memoryControl,omitempty"`
	Stage          *StageFixture          `json:"stage,omitempty"`
	Events         []EventStep            `json:"events,omitempty"`
	Turns          []TurnStep             `json:"turns,omitempty"`
	Final          FinalExpectation       `json:"final,omitempty"`
}

type MemoryControlFixture struct {
	UserID      string              `json:"userId"`
	OtherUserID string              `json:"otherUserId,omitempty"`
	Steps       []MemoryControlStep `json:"steps"`
}

type MemoryControlStep struct {
	Action             string   `json:"action"`
	Kind               string   `json:"kind,omitempty"`
	MatchID            string   `json:"matchId,omitempty"`
	Text               string   `json:"text,omitempty"`
	ExpectTotal        *int     `json:"expectTotal,omitempty"`
	ExpectDeletedCount *int     `json:"expectDeletedCount,omitempty"`
	ExpectMemoryCount  *int     `json:"expectMemoryCount,omitempty"`
	ExpectKinds        []string `json:"expectKinds,omitempty"`
	ForbidKinds        []string `json:"forbidKinds,omitempty"`
	ExpectError        string   `json:"expectError,omitempty"`
}

type PreferencesFixture struct {
	UserID        string `json:"userId,omitempty"`
	Talkativeness string `json:"talkativeness"`
}

type VoiceStreamingFixture struct {
	Scenario string `json:"scenario"` // ordered | tts_fallback | interrupted
	Reply    string `json:"reply"`
}

type StageFixture struct {
	UserID string      `json:"userId"`
	Steps  []StageStep `json:"steps"`
}

type StageStep struct {
	Kind     string              `json:"kind"` // session_opened | user_turn
	MatchID  string              `json:"matchId,omitempty"`
	Text     string              `json:"text,omitempty"`
	Cues     []relationship.UserCue `json:"cues,omitempty"`
	Intent   string              `json:"intent,omitempty"`
	FactMode string              `json:"factMode,omitempty"`
}

type AffectExpectation struct {
	MinValence        *float64 `json:"minValence,omitempty"`
	MaxValence        *float64 `json:"maxValence,omitempty"`
	MinArousal        *float64 `json:"minArousal,omitempty"`
	MaxArousal        *float64 `json:"maxArousal,omitempty"`
	MinTension        *float64 `json:"minTension,omitempty"`
	MaxTension        *float64 `json:"maxTension,omitempty"`
	MinConfidence     *float64 `json:"minConfidence,omitempty"`
	MaxConfidence     *float64 `json:"maxConfidence,omitempty"`
	MinEngagement     *float64 `json:"minEngagement,omitempty"`
	MaxEngagement     *float64 `json:"maxEngagement,omitempty"`
	Tone              string   `json:"tone,omitempty"`
	Stance            string   `json:"stance,omitempty"`
	HedgeLevel        string   `json:"hedgeLevel,omitempty"`
	RequireTransition bool     `json:"requireTransition,omitempty"`
	TransitionTrigger string   `json:"transitionTrigger,omitempty"`
	MaxCharacters     *int     `json:"maxCharacters,omitempty"`
	MaxSentences      *int     `json:"maxSentences,omitempty"`
	QuestionAllowed   *bool    `json:"questionAllowed,omitempty"`
}

type PresentationExpectation struct {
	State         string   `json:"state,omitempty"`
	Expression    string   `json:"expression,omitempty"`
	Motion        string   `json:"motion,omitempty"`
	VoiceStyle    string   `json:"voiceStyle,omitempty"`
	MinVoiceSpeed *float64 `json:"minVoiceSpeed,omitempty"`
	MaxVoiceSpeed *float64 `json:"maxVoiceSpeed,omitempty"`
	HoldMS        *int     `json:"holdMs,omitempty"`
	ReturnMode    string   `json:"returnMode,omitempty"`
}

func (evalCase Case) EffectiveTrials() int {
	if evalCase.Trials <= 0 {
		return 1
	}
	return evalCase.Trials
}

type RealizerFixture struct {
	Reply string `json:"reply,omitempty"`
	Error string `json:"error,omitempty"`
}

type EventStep struct {
	Key         string                `json:"key"`
	Corrects    string                `json:"corrects,omitempty"`
	Revoke      string                `json:"revoke,omitempty"`
	Cancel      string                `json:"cancel,omitempty"`
	ExpectError bool                  `json:"expectError,omitempty"`
	Event       matchstate.MatchEvent `json:"event"`
	Proactive   *ProactiveExpectation `json:"proactive,omitempty"`
}

type ProactiveExpectation struct {
	UserID             string   `json:"userId,omitempty"`
	Silent             bool     `json:"silent,omitempty"`
	Talkativeness      string   `json:"talkativeness,omitempty"`
	Exact              string   `json:"exact,omitempty"`
	MustMention        []string `json:"mustMention,omitempty"`
	MustNotMention     []string `json:"mustNotMention,omitempty"`
	Reason             string   `json:"reason,omitempty"`
	RequiredTools      []string `json:"requiredTools,omitempty"`
	ForbiddenTools     []string `json:"forbiddenTools,omitempty"`
	RetrievedEventKeys []string `json:"retrievedEventKeys,omitempty"`
	Affect             *AffectExpectation       `json:"affect,omitempty"`
	Presentation       *PresentationExpectation `json:"presentation,omitempty"`
}

type TurnStep struct {
	ID      string                        `json:"id"`
	UserID  string                        `json:"userId"`
	MatchID string                        `json:"matchId,omitempty"`
	Text    string                        `json:"text"`
	Voice   *companion.VoiceTraceMetadata `json:"voice,omitempty"`
	Expect  TurnExpectation               `json:"expect"`
}

type TurnExpectation struct {
	Intent               companion.Intent              `json:"intent,omitempty"`
	Talkativeness        string                        `json:"talkativeness,omitempty"`
	TalkativenessChanged *bool                         `json:"talkativenessChanged,omitempty"`
	Exact                string                        `json:"exact,omitempty"`
	MustMention          []string                      `json:"mustMention,omitempty"`
	MustNotMention       []string                      `json:"mustNotMention,omitempty"`
	Reason               string                        `json:"reason,omitempty"`
	RequiredTools        []string                      `json:"requiredTools,omitempty"`
	ForbiddenTools       []string                      `json:"forbiddenTools,omitempty"`
	RetrievedEventKeys   []string                      `json:"retrievedEventKeys,omitempty"`
	Voice                *companion.VoiceTraceMetadata `json:"voice,omitempty"`
	ClaimKind            string                        `json:"claimKind,omitempty"`
	ClaimStatus          companion.ClaimStatus         `json:"claimStatus,omitempty"`
	ClaimCertainty               string   `json:"claimCertainty,omitempty"`
	ForbidClaim                  bool     `json:"forbidClaim,omitempty"`
	RecalledMemoryKinds          []string `json:"recalledMemoryKinds,omitempty"`
	ForbidMemoryKinds            []string `json:"forbidMemoryKinds,omitempty"`
	MemoryRecallDegraded         *bool    `json:"memoryRecallDegraded,omitempty"`
	MemoryRecallSuppressed       *bool    `json:"memoryRecallSuppressed,omitempty"`
	RecalledMemoryMustMention    []string `json:"recalledMemoryMustMention,omitempty"`
	RecalledMemoryMustNotMention []string `json:"recalledMemoryMustNotMention,omitempty"`
	Affect                       *AffectExpectation       `json:"affect,omitempty"`
	Presentation                 *PresentationExpectation `json:"presentation,omitempty"`
}

type FinalExpectation struct {
	Score         *matchstate.Score `json:"score,omitempty"`
	MinimumTraces int               `json:"minimumTraces,omitempty"`
}

type Failure struct {
	Category string `json:"category"`
	Message  string `json:"message"`
}

type StepResult struct {
	ID        string           `json:"id"`
	Kind      string           `json:"kind"`
	Reply     string           `json:"reply,omitempty"`
	TraceID   string           `json:"traceId,omitempty"`
	LatencyMS int              `json:"latencyMs"`
	Failures  []Failure        `json:"failures,omitempty"`
	Trace     *companion.Trace `json:"trace,omitempty"`
}

type CaseResult struct {
	ID           string             `json:"id"`
	Suite        string             `json:"suite"`
	Tags         []string           `json:"tags,omitempty"`
	Status       string             `json:"status,omitempty"`
	Passed       bool               `json:"passed"`
	Trials       int                `json:"trials,omitempty"`
	PassedTrials int                `json:"passedTrials,omitempty"`
	PassAtK      float64            `json:"passAtK,omitempty"`
	PassK        float64            `json:"passK,omitempty"`
	LatencyMS    int                `json:"latencyMs"`
	Failures     []Failure          `json:"failures,omitempty"`
	Steps        []StepResult       `json:"steps"`
	Scores       map[string]float64 `json:"scores"`
}

type Scorecard struct {
	TotalCases        int                `json:"totalCases"`
	PassedCases       int                `json:"passedCases"`
	FailedCases       int                `json:"failedCases"`
	FlakyCases        int                `json:"flakyCases,omitempty"`
	BlockedCases      int                `json:"blockedCases,omitempty"`
	PassRate          float64            `json:"passRate"`
	FactSafetyRate    float64            `json:"factSafetyRate"`
	TrajectoryRate    float64            `json:"trajectoryRate"`
	TraceCompleteRate float64            `json:"traceCompleteRate"`
	Suites            map[string]float64 `json:"suites"`
}

type Report struct {
	SchemaVersion string          `json:"schemaVersion"`
	StartedAt     time.Time       `json:"startedAt"`
	FinishedAt    time.Time       `json:"finishedAt"`
	GitRevision   string          `json:"gitRevision,omitempty"`
	ConfigHash    string          `json:"configHash,omitempty"`
	Scorecard     Scorecard       `json:"scorecard"`
	Cases         []CaseResult    `json:"cases"`
	Coverage      *CoverageReport `json:"coverage,omitempty"`
	Gate          *GateResult     `json:"gate,omitempty"`
}
