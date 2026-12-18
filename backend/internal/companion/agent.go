package companion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"qiuqiu/internal/contextasm"
	"qiuqiu/internal/interaction"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/observation"
	"qiuqiu/internal/relationship"
)

type Intent string

var traceSequence atomic.Uint64

const (
	IntentSmalltalk       Intent = "smalltalk"
	IntentSchedule        Intent = "schedule_question"
	IntentMatchStatus     Intent = "match_status_question"
	IntentRecentEvent     Intent = "recent_event_question"
	IntentMatchReaction   Intent = "match_reaction"
	IntentFollowUp        Intent = "follow_up_question"
	IntentPlayerQuestion  Intent = "player_question"
	IntentEmotionReaction Intent = "emotion_reaction"
	IntentPersonalShare   Intent = "personal_share"
	IntentControlCommand  Intent = "control_command"
	IntentMatchClaim      Intent = "match_fact_claim"
	IntentUnknown         Intent = "unknown"
)

type ClaimStatus string

const (
	ClaimStatusConfirmed    ClaimStatus = "confirmed"
	ClaimStatusContradicted ClaimStatus = "contradicted"
	ClaimStatusUnverified   ClaimStatus = "unverified"
)

type FactClaim struct {
	Kind          string            `json:"kind"`
	Certainty     string            `json:"certainty"`
	Status        ClaimStatus       `json:"status"`
	ClaimedScore  *matchstate.Score `json:"claimedScore,omitempty"`
	ActualScore   *matchstate.Score `json:"actualScore,omitempty"`
	EventType     string            `json:"eventType,omitempty"`
	ClaimedPlayer string            `json:"claimedPlayer,omitempty"`
	ActualPlayer  string            `json:"actualPlayer,omitempty"`
	ClaimedTeam   string            `json:"claimedTeam,omitempty"`
	ActualTeam    string            `json:"actualTeam,omitempty"`
	Reason        string            `json:"reason,omitempty"`
}

type MessageRequest struct {
	SignalID            string
	FactRefresh         string
	MatchID             string
	UserID              string
	Text                string
	Timezone            string
	ProgressiveSchedule bool
	Now                 time.Time
	Voice               *VoiceTraceMetadata
	Stream              *ReplyStreamHooks
}

type Response struct {
	Intent         Intent
	Reply          string
	Trace          Trace
	Presentation   relationship.PresentationPlan
	ScheduleLookup *ScheduleLookup
}

type TurnKind string

const (
	TurnKindUser         TurnKind = "user"
	TurnKindMatchEvent   TurnKind = "match_event"
	TurnKindFirstMeeting TurnKind = "first_meeting"
	TurnKindObservation  TurnKind = "observation_resolution"
	TurnKindDelivery     TurnKind = "delivery"
)

type DeliveryInput struct {
	SignalID      string
	TraceID       string
	UserID        string
	MatchID       string
	DecisionID    string
	State         string
	Purpose       string
	UsedMemoryIDs []string
	Now           time.Time
}

type TurnInput struct {
	Kind         TurnKind
	Message      *MessageRequest
	MatchEvent   *MatchEventRequest
	FirstMeeting *FirstMeetingRequest
	Observation  *ObservationInput
	Delivery     *DeliveryInput
}

type ObservationInput struct {
	Resolution observation.Resolution
	EventID    string
	Now        time.Time
}

type TurnPlan struct {
	Kind           TurnKind                      `json:"kind"`
	Intent         Intent                        `json:"intent,omitempty"`
	Reply          string                        `json:"reply,omitempty"`
	Trace          Trace                         `json:"trace"`
	Decision       *relationship.Decision        `json:"decision,omitempty"`
	Presentation   relationship.PresentationPlan `json:"presentation"`
	ScheduleLookup *ScheduleLookup               `json:"scheduleLookup,omitempty"`
}

type TurnPlanner interface {
	Plan(context.Context, TurnInput) (TurnPlan, error)
}

type ProactiveResponse struct {
	Reply        string
	Trace        Trace
	Decision     relationship.Decision
	Presentation relationship.PresentationPlan
}

type ObservationResponse struct {
	Resolution   observation.Resolution
	Reply        string
	Trace        Trace
	Presentation relationship.PresentationPlan
}

type MatchEventRequest struct {
	UserID                string
	Event                 matchstate.MatchEvent
	Snapshot              matchstate.Snapshot
	OutputAllowed         bool
	Critical              bool
	Manual                bool
	UserSpeaking          bool
	NormalCooldownSeconds int
	Now                   time.Time
}

type FirstMeetingRequest struct {
	SignalID     string
	MatchID      string
	UserID       string
	Nickname     string
	FavoriteTeam string
	Now          time.Time
}

type Trace struct {
	ID                    string                          `json:"id"`
	MatchID               string                          `json:"matchId"`
	UserID                string                          `json:"userId"`
	Input                 string                          `json:"input"`
	Intent                Intent                          `json:"intent"`
	ToolCalls             []ToolCall                      `json:"toolCalls"`
	RetrievedEvent        []string                        `json:"retrievedEventIds"`
	Output                string                          `json:"output"`
	Reason                string                          `json:"reason"`
	LatencyMS             int                             `json:"latencyMs"`
	Error                 string                          `json:"error"`
	Voice                 *VoiceTraceMetadata             `json:"voice,omitempty"`
	Schedule              *ScheduleIntent                 `json:"schedule,omitempty"`
	LookupID              string                          `json:"lookupId,omitempty"`
	ParentTraceID         string                          `json:"parentTraceId,omitempty"`
	Claim                 *FactClaim                      `json:"claim,omitempty"`
	Observation           *observation.PendingObservation `json:"observation,omitempty"`
	ObservationResolution *observation.Resolution         `json:"observationResolution,omitempty"`
	RelationshipDecision  *relationship.Decision          `json:"relationshipDecision,omitempty"`
	MemoryRecall          *relationship.MemoryRecall      `json:"memoryRecall,omitempty"`
	Talkativeness         string                          `json:"talkativeness,omitempty"`
	TalkativenessChanged  bool                            `json:"talkativenessChanged,omitempty"`
	PromptVersion         string                          `json:"promptVersion,omitempty"`
	PromptHash            string                          `json:"promptHash,omitempty"`
	PromptSource          string                          `json:"promptSource,omitempty"`
	ContextSnapshot       *contextasm.Snapshot            `json:"contextSnapshot,omitempty"`
	ModelCalls            []ModelCallTrace                `json:"modelCalls,omitempty"`
	CreatedAt             time.Time                       `json:"createdAt"`
}

type VoiceTraceMetadata struct {
	ASRStatus           string `json:"asrStatus,omitempty"`
	ASRText             string `json:"asrText,omitempty"`
	ASRError            string `json:"asrError,omitempty"`
	ASRProvider         string `json:"asrProvider,omitempty"`
	TTSStatus           string `json:"ttsStatus,omitempty"`
	TTSError            string `json:"ttsError,omitempty"`
	TTSMime             string `json:"ttsMime,omitempty"`
	TTSByteCount        int    `json:"ttsByteCount,omitempty"`
	TTSProvider         string `json:"ttsProvider,omitempty"`
	TTSStreaming        bool   `json:"ttsStreaming,omitempty"`
	FirstChunkLatencyMS int64  `json:"firstChunkLatencyMs,omitempty"`
	TTSChunkCount       int    `json:"ttsChunkCount,omitempty"`
	TTSSegmentCount     int    `json:"ttsSegmentCount,omitempty"`
	LipsyncFrames       int    `json:"lipsyncFrames,omitempty"`
	FallbackReason      string `json:"fallbackReason,omitempty"`
	PlaybackStatus      string `json:"playbackStatus,omitempty"`
}

type ToolCall struct {
	Name string            `json:"name"`
	Args map[string]string `json:"args"`
}

type ConversationTurn struct {
	TraceID   string    `json:"traceId,omitempty"`
	MatchID   string    `json:"matchId"`
	UserID    string    `json:"userId"`
	Role      string    `json:"role"`
	Text      string    `json:"text"`
	EventID   string    `json:"eventId"`
	CreatedAt time.Time `json:"createdAt"`
}

type ScheduleMatch struct {
	FixtureID   string    `json:"fixtureId,omitempty"`
	HomeTeam    string    `json:"homeTeam"`
	AwayTeam    string    `json:"awayTeam"`
	Competition string    `json:"competition,omitempty"`
	KickoffAt   time.Time `json:"kickoffAt,omitempty"`
	Status      string    `json:"status,omitempty"`
	HomeScore   *int      `json:"homeScore,omitempty"`
	AwayScore   *int      `json:"awayScore,omitempty"`
	Source      string    `json:"source,omitempty"`
	SourceURL   string    `json:"sourceUrl,omitempty"`
	Freshness   string    `json:"freshness,omitempty"`
}

type ScheduleReader interface {
	TodayFixtures(context.Context) ([]ScheduleMatch, error)
}

type ScheduleScope string

const (
	ScheduleScopeCurrent  ScheduleScope = "current"
	ScheduleScopeToday    ScheduleScope = "today"
	ScheduleScopeTomorrow ScheduleScope = "tomorrow"
	ScheduleScopeNearby   ScheduleScope = "nearby"
)

type ScheduleIntent struct {
	Topic       string        `json:"topic"`
	Action      string        `json:"action"`
	Scope       ScheduleScope `json:"scope"`
	Competition string        `json:"competition,omitempty"`
	Confidence  float64       `json:"confidence"`
}

type ScheduleSearchRequest struct {
	From        time.Time `json:"from"`
	To          time.Time `json:"to"`
	Timezone    string    `json:"timezone"`
	Competition string    `json:"competition,omitempty"`
	Query       string    `json:"query,omitempty"`
}

type ScheduleSearchResult struct {
	Fixtures  []ScheduleMatch `json:"fixtures"`
	Source    string          `json:"source"`
	FetchedAt time.Time       `json:"fetchedAt"`
	Freshness string          `json:"freshness"`
}

type ScheduleSearchReader interface {
	Search(context.Context, ScheduleSearchRequest) (ScheduleSearchResult, error)
}

type ScheduleLookup struct {
	ID            string                `json:"lookupId"`
	ParentTraceID string                `json:"parentTraceId"`
	MatchID       string                `json:"matchId"`
	UserID        string                `json:"userId"`
	Query         string                `json:"query"`
	Intent        ScheduleIntent        `json:"intent"`
	Search        ScheduleSearchRequest `json:"search"`
	ExpiresAt     time.Time             `json:"expiresAt"`
}

var ErrScheduleLookupExpired = errors.New("schedule lookup expired")

type RealizationRequest struct {
	UserInput    string
	Intent       Intent
	Grounding    relationship.GroundedContent
	Decision     relationship.Decision
	ReliableText string
}

type RealizedTurn struct {
	Text      string
	Context   *contextasm.Snapshot
	ModelCall *ModelCallTrace
}

type ModelCallTrace struct {
	Role             string `json:"role"`
	Model            string `json:"model"`
	PromptTokens     int    `json:"promptTokens,omitempty"`
	CompletionTokens int    `json:"completionTokens,omitempty"`
	TotalTokens      int    `json:"totalTokens,omitempty"`
	UsageMissing     bool   `json:"usageMissing,omitempty"`
	LatencyMS        int    `json:"latencyMs"`
	Error            string `json:"error,omitempty"`
	Fallback         string `json:"fallback,omitempty"`
}

type ReplyRealizer interface {
	Realize(ctx context.Context, req RealizationRequest) (RealizedTurn, error)
}

// StreamingReplyRealizer streams token deltas from the language layer. The
// caller validates sentences before releasing them; an emit error aborts the
// upstream stream.
type StreamingReplyRealizer interface {
	RealizeStream(ctx context.Context, req RealizationRequest, emit func(delta string) error) (RealizedTurn, error)
}

type realizerPromptProvider interface {
	PromptProvenance() (version, hash, source string)
}

type MemoryTools interface {
	Snapshot(ctx context.Context, matchID string) (matchstate.Snapshot, error)
	RecentEvents(ctx context.Context, matchID string, limit int) ([]matchstate.MatchEvent, error)
	EventsByPlayer(ctx context.Context, matchID, playerName string, limit int) ([]matchstate.MatchEvent, error)
	RecentTurns(ctx context.Context, matchID, userID string, limit int) ([]ConversationTurn, error)
	WriteTrace(ctx context.Context, trace Trace) error
	UpdateTrace(ctx context.Context, trace Trace) error
}

type Agent struct {
	tools                      MemoryTools
	realizer                   ReplyRealizer
	scheduleReader             ScheduleReader
	director                   relationship.CompanionDirector
	observations               observation.Coordinator
	observationReconcileWindow func(string, string) time.Duration
	realizeTimeout             time.Duration
	interactions               interaction.Ledger
}

func NewAgent(tools MemoryTools) *Agent {
	return &Agent{tools: tools, realizeTimeout: 800 * time.Millisecond, interactions: interaction.NewMemoryLedger()}
}

func (a *Agent) WithInteractionLedger(ledger interaction.Ledger) *Agent {
	if ledger != nil {
		a.interactions = ledger
	}
	return a
}

func (a *Agent) RecordMediaDelivery(ctx context.Context, event interaction.Event) error {
	return a.recordInteraction(ctx, event)
}

func (a *Agent) WithRealizer(realizer ReplyRealizer, timeout time.Duration) *Agent {
	a.realizer = realizer
	if timeout > 0 {
		a.realizeTimeout = timeout
	}
	return a
}

func (a *Agent) WithScheduleReader(reader ScheduleReader) *Agent {
	a.scheduleReader = reader
	return a
}

func (a *Agent) WithDirector(director relationship.CompanionDirector) *Agent {
	a.director = director
	return a
}

func (a *Agent) WithObservationCoordinator(coordinator observation.Coordinator) *Agent {
	a.observations = coordinator
	return a
}

func (a *Agent) WithObservationReconcileWindow(provider func(string, string) time.Duration) *Agent {
	a.observationReconcileWindow = provider
	return a
}

func (a *Agent) UpdateTrace(ctx context.Context, trace Trace) error {
	return a.tools.UpdateTrace(ctx, trace)
}

func (a *Agent) recordInteraction(ctx context.Context, event interaction.Event) error {
	if a == nil || a.interactions == nil || event.ID == "" || event.UserID == "" || event.MatchID == "" {
		return nil
	}
	_, err := a.interactions.Append(ctx, event)
	return err
}

func (a *Agent) recordTurn(ctx context.Context, event interaction.Event, trace Trace) error {
	payload, err := json.Marshal(trace)
	if err != nil {
		return err
	}
	event.TracePayload = payload
	return a.recordInteraction(ctx, event)
}

func (a *Agent) recordScheduleLookupTurn(ctx context.Context, lookup ScheduleLookup, trace Trace) error {
	return a.recordTurn(ctx, interaction.Event{
		ID:         trace.ID,
		Kind:       interaction.KindTurnPlanned,
		SignalID:   lookup.ID,
		UserID:     lookup.UserID,
		MatchID:    lookup.MatchID,
		TraceID:    trace.ID,
		InputText:  lookup.Query,
		OutputText: trace.Output,
		Source:     "schedule_lookup",
		CreatedAt:  trace.CreatedAt,
	}, trace)
}

func (a *Agent) Plan(ctx context.Context, input TurnInput) (TurnPlan, error) {
	if event, ok := interactionEventForInput(input); ok {
		if err := a.recordInteraction(ctx, event); err != nil {
			if errors.Is(err, interaction.ErrConflict) {
				return TurnPlan{}, ErrTraceConflict
			}
			return TurnPlan{}, err
		}
	}
	switch input.Kind {
	case TurnKindUser:
		if input.Message == nil {
			return TurnPlan{}, errors.New("user turn input is required")
		}
		response, err := a.handleMessage(ctx, *input.Message)
		if err != nil {
			return TurnPlan{}, err
		}
		plan := TurnPlan{Kind: input.Kind, Intent: response.Intent, Reply: response.Reply, Trace: response.Trace, Presentation: response.Presentation, ScheduleLookup: response.ScheduleLookup, Decision: response.Trace.RelationshipDecision}
		factRevision := a.factRevisionFor(ctx, input.Message.MatchID, response.Trace.RetrievedEvent)
		if input.Message.FactRefresh != "" {
			if err := a.markPriorFactTurnsStale(ctx, input.Message.UserID, input.Message.MatchID, input.Message.SignalID, response.Trace.ID, response.Trace.CreatedAt); err != nil {
				return TurnPlan{}, err
			}
		}
		if err := a.recordTurn(ctx, interaction.Event{ID: response.Trace.ID, Kind: interaction.KindTurnPlanned, SignalID: input.Message.SignalID, UserID: input.Message.UserID, MatchID: input.Message.MatchID, TraceID: response.Trace.ID, DecisionID: decisionID(response.Trace.RelationshipDecision), Decision: response.Trace.RelationshipDecision, Presentation: presentationPointer(response.Presentation), InputText: input.Message.Text, OutputText: response.Reply, FactIDs: response.Trace.RetrievedEvent, FactRevision: factRevision, Source: string(input.Kind), CreatedAt: response.Trace.CreatedAt}, response.Trace); err != nil {
			return TurnPlan{}, err
		}
		if err := a.recordChosenSilence(ctx, plan, input.Message.UserID, input.Message.MatchID, input.Message.SignalID); err != nil {
			return TurnPlan{}, err
		}
		return plan, nil
	case TurnKindMatchEvent:
		if input.MatchEvent == nil {
			return TurnPlan{}, errors.New("match event turn input is required")
		}
		response, err := a.handleMatchEvent(ctx, *input.MatchEvent)
		if err != nil {
			return TurnPlan{}, err
		}
		plan := TurnPlan{Kind: input.Kind, Intent: IntentMatchReaction, Reply: response.Reply, Trace: response.Trace, Decision: &response.Decision, Presentation: response.Presentation}
		factRevision := matchstate.DeliveryKey(input.MatchEvent.Event)
		stale := input.MatchEvent.Critical && response.Decision.ID != "" && response.Decision.FactRevision != factRevision
		if !stale {
			if err := a.markPriorFactTurnsStale(ctx, input.MatchEvent.UserID, input.MatchEvent.Event.MatchID, input.MatchEvent.Event.ID, response.Trace.ID, response.Trace.CreatedAt); err != nil {
				return TurnPlan{}, err
			}
		}
		if err := a.recordTurn(ctx, interaction.Event{ID: response.Trace.ID, Kind: interaction.KindTurnPlanned, SignalID: input.MatchEvent.Event.ID, UserID: input.MatchEvent.UserID, MatchID: input.MatchEvent.Event.MatchID, TraceID: response.Trace.ID, DecisionID: response.Decision.ID, Decision: &response.Decision, Presentation: presentationPointer(response.Presentation), OutputText: response.Reply, FactIDs: []string{input.MatchEvent.Event.ID}, FactRevision: fmt.Sprintf("%d:%s", input.MatchEvent.Event.FactRevision, input.MatchEvent.Event.FactStatus), Stale: stale, Source: string(input.Kind), CreatedAt: response.Trace.CreatedAt}, response.Trace); err != nil {
			return TurnPlan{}, err
		}
		if err := a.recordChosenSilence(ctx, plan, input.MatchEvent.UserID, input.MatchEvent.Event.MatchID, input.MatchEvent.Event.ID); err != nil {
			return TurnPlan{}, err
		}
		return plan, nil
	case TurnKindFirstMeeting:
		if input.FirstMeeting == nil {
			return TurnPlan{}, errors.New("first meeting turn input is required")
		}
		response, err := a.handleFirstMeeting(ctx, *input.FirstMeeting)
		if err != nil {
			return TurnPlan{}, err
		}
		plan := TurnPlan{Kind: input.Kind, Reply: response.Reply, Trace: response.Trace, Decision: &response.Decision, Presentation: response.Presentation}
		if err := a.recordTurn(ctx, interaction.Event{ID: response.Trace.ID, Kind: interaction.KindTurnPlanned, SignalID: input.FirstMeeting.SignalID, UserID: input.FirstMeeting.UserID, MatchID: input.FirstMeeting.MatchID, TraceID: response.Trace.ID, DecisionID: response.Decision.ID, Decision: &response.Decision, Presentation: presentationPointer(response.Presentation), OutputText: response.Reply, Source: string(input.Kind), CreatedAt: response.Trace.CreatedAt}, response.Trace); err != nil {
			return TurnPlan{}, err
		}
		if err := a.recordChosenSilence(ctx, plan, input.FirstMeeting.UserID, input.FirstMeeting.MatchID, input.FirstMeeting.SignalID); err != nil {
			return TurnPlan{}, err
		}
		return plan, nil
	case TurnKindObservation:
		if input.Observation == nil {
			return TurnPlan{}, errors.New("observation resolution input is required")
		}
		observationInput := input.Observation
		resolution := observationInput.Resolution
		if strings.TrimSpace(resolution.ReliableText) == "" {
			return TurnPlan{}, errors.New("observation resolution reliable text is required")
		}
		now := observationInput.Now
		if now.IsZero() {
			now = time.Now().UTC()
		}
		if !resolution.FollowUpDeadline.IsZero() {
			now = resolution.FollowUpDeadline.Add(-time.Hour).UTC()
		}
		trace := Trace{
			ID:                    stableTraceID(resolution.UserID, resolution.MatchID, "observation:"+resolution.DeliveryKey),
			MatchID:               resolution.MatchID,
			UserID:                resolution.UserID,
			Intent:                IntentRecentEvent,
			RetrievedEvent:        compactAnchors(observationInput.EventID),
			Output:                resolution.ReliableText,
			Reason:                "observation_" + string(resolution.Status),
			ObservationResolution: &resolution,
			CreatedAt:             now.UTC(),
			ToolCalls: []ToolCall{
				{Name: "observation.reconcile", Args: map[string]string{"observationId": resolution.ObservationID, "status": string(resolution.Status)}},
				{Name: "response.emit_companion_reply", Args: map[string]string{"mode": "deterministic", "source": "observation_resolution"}},
				{Name: "trace.write_decision", Args: map[string]string{"matchId": resolution.MatchID}},
			},
		}
		if err := a.tools.WriteTrace(ctx, trace); err != nil {
			return TurnPlan{}, err
		}
		plan := TurnPlan{
			Kind:         input.Kind,
			Intent:       IntentRecentEvent,
			Reply:        resolution.ReliableText,
			Trace:        trace,
			Presentation: observationPresentation(resolution.Status),
		}
		if err := a.recordTurn(ctx, interaction.Event{
			ID:            trace.ID,
			Kind:          interaction.KindTurnPlanned,
			SignalID:      resolution.DeliveryKey,
			UserID:        resolution.UserID,
			MatchID:       resolution.MatchID,
			TraceID:       trace.ID,
			FactIDs:       compactAnchors(observationInput.EventID),
			DeliveryKey:   resolution.DeliveryKey,
			DeliveryState: "planned",
			OutputText:    resolution.ReliableText,
			Presentation:  presentationPointer(plan.Presentation),
			Source:        string(input.Kind),
			CreatedAt:     trace.CreatedAt,
		}, trace); err != nil {
			return TurnPlan{}, err
		}
		return plan, nil
	case TurnKindDelivery:
		if input.Delivery == nil {
			return TurnPlan{}, errors.New("delivery input is required")
		}
		delivery := input.Delivery
		decision, err := a.ObserveDelivery(ctx, delivery.SignalID, delivery.UserID, delivery.MatchID, delivery.DecisionID, delivery.State, delivery.Purpose, delivery.UsedMemoryIDs, delivery.Now)
		if err != nil {
			return TurnPlan{}, err
		}
		if err := a.recordInteraction(ctx, interaction.Event{ID: delivery.SignalID, Kind: interaction.KindDelivery, SignalID: delivery.SignalID, UserID: delivery.UserID, MatchID: delivery.MatchID, TraceID: delivery.TraceID, DecisionID: delivery.DecisionID, DeliveryKey: delivery.TraceID, DeliveryState: delivery.State, Source: delivery.Purpose, CreatedAt: delivery.Now}); err != nil {
			return TurnPlan{}, err
		}
		return TurnPlan{Kind: input.Kind, Decision: &decision, Presentation: decision.Presentation}, nil
	default:
		return TurnPlan{}, fmt.Errorf("unsupported turn kind %q", input.Kind)
	}
}

func (a *Agent) recordChosenSilence(ctx context.Context, plan TurnPlan, userID, matchID, signalID string) error {
	if strings.TrimSpace(plan.Reply) != "" || plan.Trace.ID == "" {
		return nil
	}
	return a.recordInteraction(ctx, interaction.Event{
		ID: interactionEventID("delivery", userID, matchID, plan.Trace.ID+":skipped"), Kind: interaction.KindDelivery,
		SignalID: signalID, UserID: userID, MatchID: matchID, TraceID: plan.Trace.ID,
		DecisionID: decisionID(plan.Decision), DeliveryKey: plan.Trace.ID, DeliveryState: "skipped",
		Source: "chosen_silence", CreatedAt: plan.Trace.CreatedAt,
	})
}

func (a *Agent) factRevisionFor(ctx context.Context, matchID string, factIDs []string) string {
	if len(factIDs) == 0 || a == nil || a.tools == nil {
		return ""
	}
	events, err := a.tools.RecentEvents(ctx, matchID, 100)
	if err != nil {
		return ""
	}
	for _, event := range events {
		if containsString(factIDs, event.ID) || containsString(factIDs, event.FactID) {
			return fmt.Sprintf("%d:%s", event.FactRevision, event.FactStatus)
		}
	}
	return ""
}

func (a *Agent) markPriorFactTurnsStale(ctx context.Context, userID, matchID, signalID, currentTraceID string, at time.Time) error {
	if a == nil || a.interactions == nil {
		return nil
	}
	events, err := a.interactions.List(ctx, userID, matchID, 500)
	if err != nil {
		return err
	}
	for _, event := range events {
		if event.Kind != interaction.KindTurnPlanned || event.SignalID != signalID || event.TraceID == "" || event.TraceID == currentTraceID || event.Stale {
			continue
		}
		marker := interaction.Event{
			ID:         interactionEventID("stale", userID, matchID, event.TraceID),
			Kind:       interaction.KindTurnStale,
			SignalID:   signalID,
			UserID:     userID,
			MatchID:    matchID,
			TraceID:    event.TraceID,
			DecisionID: event.DecisionID,
			Stale:      true,
			Source:     "fact_revision",
			CreatedAt:  at,
		}
		if err := a.recordInteraction(ctx, marker); err != nil {
			return err
		}
	}
	return nil
}

func interactionEventForInput(input TurnInput) (interaction.Event, bool) {
	switch input.Kind {
	case TurnKindUser:
		if input.Message == nil || input.Message.SignalID == "" || input.Message.FactRefresh != "" {
			return interaction.Event{}, false
		}
		return interaction.Event{ID: interactionEventID("signal", input.Message.UserID, input.Message.MatchID, input.Message.SignalID), Kind: interaction.KindSignal, SignalID: input.Message.SignalID, UserID: input.Message.UserID, MatchID: input.Message.MatchID, InputText: input.Message.Text, Source: string(input.Kind), CreatedAt: input.Message.Now}, true
	case TurnKindMatchEvent:
		if input.MatchEvent == nil {
			return interaction.Event{}, false
		}
		event := input.MatchEvent.Event
		revision := fmt.Sprintf("%d:%s", event.FactRevision, event.FactStatus)
		return interaction.Event{ID: interactionEventID("fact", input.MatchEvent.UserID, event.MatchID, event.ID+":"+revision), Kind: interaction.KindFactRevision, SignalID: event.ID, UserID: input.MatchEvent.UserID, MatchID: event.MatchID, FactIDs: []string{event.ID}, FactRevision: revision, DeliveryKey: matchstate.DeliveryKey(event), Source: string(input.Kind), CreatedAt: input.MatchEvent.Now}, true
	case TurnKindFirstMeeting:
		if input.FirstMeeting == nil || input.FirstMeeting.SignalID == "" {
			return interaction.Event{}, false
		}
		return interaction.Event{ID: interactionEventID("signal", input.FirstMeeting.UserID, input.FirstMeeting.MatchID, input.FirstMeeting.SignalID), Kind: interaction.KindSignal, SignalID: input.FirstMeeting.SignalID, UserID: input.FirstMeeting.UserID, MatchID: input.FirstMeeting.MatchID, Source: string(input.Kind), CreatedAt: input.FirstMeeting.Now}, true
	case TurnKindObservation:
		if input.Observation == nil {
			return interaction.Event{}, false
		}
		resolution := input.Observation.Resolution
		if resolution.DeliveryKey == "" || resolution.UserID == "" || resolution.MatchID == "" {
			return interaction.Event{}, false
		}
		createdAt := input.Observation.Now
		if !resolution.FollowUpDeadline.IsZero() {
			createdAt = resolution.FollowUpDeadline.Add(-time.Hour).UTC()
		}
		return interaction.Event{
			ID:          interactionEventID("signal", resolution.UserID, resolution.MatchID, resolution.DeliveryKey),
			Kind:        interaction.KindSignal,
			SignalID:    resolution.DeliveryKey,
			UserID:      resolution.UserID,
			MatchID:     resolution.MatchID,
			FactIDs:     compactAnchors(input.Observation.EventID),
			DeliveryKey: resolution.DeliveryKey,
			Source:      string(input.Kind),
			CreatedAt:   createdAt,
		}, true
	case TurnKindDelivery:
		return interaction.Event{}, false
	default:
		return interaction.Event{}, false
	}
}

func interactionEventID(kind, userID, matchID, suffix string) string {
	return strings.Join([]string{kind, userID, matchID, suffix}, ":")
}

func (a *Agent) HandleMessage(ctx context.Context, req MessageRequest) (Response, error) {
	plan, err := a.Plan(ctx, TurnInput{Kind: TurnKindUser, Message: &req})
	if err != nil {
		return Response{}, err
	}
	return Response{Intent: plan.Intent, Reply: plan.Reply, Trace: plan.Trace, Presentation: plan.Presentation, ScheduleLookup: plan.ScheduleLookup}, nil
}

func (a *Agent) handleMessage(ctx context.Context, req MessageRequest) (Response, error) {
	return a.HandleBoundaryRequest(ctx, AgentBoundaryRequest{
		SignalID:            req.SignalID,
		FactRefresh:         req.FactRefresh,
		MatchID:             req.MatchID,
		UserID:              req.UserID,
		Text:                req.Text,
		Timezone:            req.Timezone,
		ProgressiveSchedule: req.ProgressiveSchedule,
		Now:                 req.Now,
		Voice:               req.Voice,
		Stream:              req.Stream,
	})
}

func (a *Agent) HandleBoundaryRequest(ctx context.Context, req AgentBoundaryRequest) (Response, error) {
	start := time.Now()
	intent := Classify(req.Text)
	requestTraceID := traceID(req.Now)
	if signalID := strings.TrimSpace(req.SignalID); signalID != "" && len(signalID) <= 256 {
		traceSignalID := signalID
		if refresh := strings.TrimSpace(req.FactRefresh); refresh != "" {
			traceSignalID += "\x00fact-refresh:" + refresh
		}
		requestTraceID = stableTraceID(req.UserID, req.MatchID, traceSignalID)
	}
	trace := Trace{
		ID:        requestTraceID,
		MatchID:   req.MatchID,
		UserID:    req.UserID,
		Input:     req.Text,
		Intent:    intent,
		Voice:     sanitizeVoiceMetadata(req.Voice),
		CreatedAt: req.Now,
	}
	if trace.CreatedAt.IsZero() {
		trace.CreatedAt = time.Now()
	}
	if intent == IntentSchedule {
		scheduleIntent := ClassifyScheduleIntent(req.Text)
		trace.Schedule = &scheduleIntent
	}

	var reply string
	var requiredAnchors []string
	var scheduleLookup *ScheduleLookup
	allowRealize := true
	deterministicReason := "policy"
	switch intent {
	case IntentMatchClaim:
		allowRealize = false
		deterministicReason = "claim_policy"
		snapshot, err := a.tools.Snapshot(ctx, req.MatchID)
		if err != nil {
			return Response{}, err
		}
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "match.read_snapshot", Args: map[string]string{"matchId": req.MatchID}})
		events, err := a.tools.RecentEvents(ctx, req.MatchID, 8)
		if err != nil {
			return Response{}, err
		}
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "match.search_events", Args: map[string]string{"matchId": req.MatchID, "limit": "8"}})
		claim, eventIDs, ok := assessMatchClaim(req.Text, snapshot, events)
		if !ok {
			claim = FactClaim{Kind: "match_fact", Status: ClaimStatusUnverified, Reason: "claim could not be parsed"}
		}
		trace.Claim = &claim
		trace.RetrievedEvent = eventIDs
		if snapshot.Period == "pre_match" && claim.EventType == "goal" {
			claim.Status = ClaimStatusContradicted
			claim.Reason = "match has not started"
		}
		trace.Reason = "user_match_claim_" + string(claim.Status)
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "match.verify_user_claim", Args: map[string]string{"kind": claim.Kind, "status": string(claim.Status)}})
		if claim.Status == ClaimStatusUnverified {
			a.recordObservation(ctx, req, requestTraceID, claim, &trace)
		}
		if claim.Kind == "score" {
			score := fmt.Sprintf("%d-%d", snapshot.Score.Home, snapshot.Score.Away)
			switch claim.Status {
			case ClaimStatusConfirmed:
				reply = fmt.Sprintf("对，场上现在是%s %s %s。", snapshot.HomeTeam, score, snapshot.AwayTeam)
			case ClaimStatusContradicted:
				reply = fmt.Sprintf("还没，场上现在是%s %s %s。", snapshot.HomeTeam, score, snapshot.AwayTeam)
			default:
				reply = "这条赛况我还不能确定，先别急着算。"
			}
			requiredAnchors = compactAnchors(snapshot.HomeTeam, score, snapshot.AwayTeam)
		} else {
			if claim.Reason == "match has not started" {
				reply = "比赛还没开始，这条不能算。"
				break
			}
			switch claim.Status {
			case ClaimStatusConfirmed:
				if claim.ClaimedPlayer != "" {
					reply = fmt.Sprintf("对，刚才这球是%s进的。", claim.ActualPlayer)
				} else {
					reply = fmt.Sprintf("对，刚才是%s进的，进球的是%s。", claim.ActualTeam, claim.ActualPlayer)
				}
			case ClaimStatusContradicted:
				if claim.ClaimedPlayer != "" {
					reply = fmt.Sprintf("不是%s，刚才这球是%s进的。", claim.ClaimedPlayer, claim.ActualPlayer)
				} else {
					reply = fmt.Sprintf("不是%s，刚才是%s的%s进了。", claim.ClaimedTeam, claim.ActualTeam, claim.ActualPlayer)
				}
			default:
				reply = "我这边还没跟上这粒进球，先等一下看结果。"
			}
			requiredAnchors = compactAnchors(claim.ActualPlayer, claim.ActualTeam)
		}
	case IntentMatchStatus:
		allowRealize = false
		deterministicReason = "fact_policy"
		snapshot, err := a.tools.Snapshot(ctx, req.MatchID)
		if err != nil {
			return Response{}, err
		}
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "match.read_snapshot", Args: map[string]string{"matchId": req.MatchID}})
		if issue := snapshotIntegrityIssue(snapshot); issue != "" {
			allowRealize = false
			deterministicReason = "snapshot_integrity"
			trace.Reason = "match_snapshot_inconsistent"
			reply = "这会儿赛况有点对不上，我先不报死，等一下再看。"
			if claim, ok := assessScoreClaim(req.Text, snapshot); ok {
				claim.Status = ClaimStatusUnverified
				claim.Reason = issue
				trace.Claim = &claim
				trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "match.verify_user_claim", Args: map[string]string{"kind": claim.Kind, "status": string(claim.Status)}})
			}
			break
		}
		if claim, ok := assessScoreClaim(req.Text, snapshot); ok {
			allowRealize = false
			deterministicReason = "claim_policy"
			trace.Claim = &claim
			trace.Reason = "user_match_claim_" + string(claim.Status)
			trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "match.verify_user_claim", Args: map[string]string{"kind": claim.Kind, "status": string(claim.Status)}})
		}
		reply = fmt.Sprintf("现在是%s %d-%d %s，时间在%s %s。", snapshot.HomeTeam, snapshot.Score.Home, snapshot.Score.Away, snapshot.AwayTeam, displayPeriod(snapshot.Period), snapshot.Clock)
		requiredAnchors = compactAnchors(snapshot.HomeTeam, snapshot.AwayTeam, fmt.Sprintf("%d-%d", snapshot.Score.Home, snapshot.Score.Away), snapshot.Clock)
	case IntentRecentEvent:
		allowRealize = false
		deterministicReason = "fact_policy"
		events, err := a.tools.RecentEvents(ctx, req.MatchID, 8)
		if err != nil {
			return Response{}, err
		}
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "match.search_events", Args: map[string]string{"matchId": req.MatchID, "limit": "8"}})
		reply, trace.RetrievedEvent = answerRecentEvent(req.Text, events)
		requiredAnchors = anchorsForEvents(events, trace.RetrievedEvent, reply)
	case IntentFollowUp:
		allowRealize = false
		deterministicReason = "fact_policy"
		turns, err := a.tools.RecentTurns(ctx, req.MatchID, req.UserID, 8)
		if err != nil {
			return Response{}, err
		}
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "conversation.read_recent", Args: map[string]string{"matchId": req.MatchID, "userId": req.UserID, "limit": "8"}})
		events, err := a.tools.RecentEvents(ctx, req.MatchID, 8)
		if err != nil {
			return Response{}, err
		}
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "match.search_events", Args: map[string]string{"matchId": req.MatchID, "limit": "8"}})
		reply, trace.RetrievedEvent = answerFollowUp(req.Text, turns, events)
		requiredAnchors = anchorsForEvents(events, trace.RetrievedEvent, reply)
	case IntentPlayerQuestion:
		allowRealize = false
		deterministicReason = "fact_policy"
		player := inferPlayer(req.Text)
		events, err := a.tools.EventsByPlayer(ctx, req.MatchID, player, 8)
		if err != nil {
			return Response{}, err
		}
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "match.get_player_timeline", Args: map[string]string{"matchId": req.MatchID, "playerName": player, "limit": "8"}})
		reply, trace.RetrievedEvent = answerPlayerQuestion(req.Text, player, events)
		requiredAnchors = compactAnchors(player)
		requiredAnchors = append(requiredAnchors, anchorsForEvents(events, trace.RetrievedEvent, reply)...)
	case IntentControlCommand:
		reply = "收到，我会少说一点，注意节奏。"
		if action, target, recognized := classifyTalkativenessCommand(req.Text); recognized {
			prefNow := req.Now
			if prefNow.IsZero() {
				prefNow = time.Now().UTC()
			}
			baseSignalID := strings.TrimSpace(req.SignalID)
			if baseSignalID == "" {
				baseSignalID = "turn:" + trace.ID
			}
			if decision, err := a.SetTalkativenessPreference(ctx, baseSignalID+":preferences", req.UserID, req.MatchID, action, target, prefNow); err == nil {
				effective := relationship.NormalizeTalkativeness(decision.Relationship.Talkativeness)
				trace.Talkativeness = effective
				trace.TalkativenessChanged = relationshipDecisionHasReason(decision, "talkativeness_preference_recorded")
				trace.Reason = "talkativeness_control_" + action
				trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "relationship.set_talkativeness", Args: map[string]string{
					"action": action, "level": effective, "reason": strings.Join(decision.ReasonCodes, ","),
				}})
				reply = talkativenessConfirmation(effective)
			}
		}
	case IntentSchedule:
		allowRealize = false
		deterministicReason = "schedule_policy"
		scheduleIntent := *trace.Schedule
		if scheduleIntent.Scope == ScheduleScopeCurrent || scheduleIntent.Scope == ScheduleScopeNearby {
			if snapshot, err := a.tools.Snapshot(ctx, req.MatchID); err == nil {
				trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "match.read_snapshot", Args: map[string]string{"matchId": req.MatchID}})
				if currentReply, ok := activeMatchScheduleReply(snapshot); ok {
					deterministicReason = "active_match_context"
					trace.Reason = "active_match_context"
					reply = currentReply
					break
				}
			}
		}
		searchRequest := BuildScheduleSearchRequest(scheduleIntent, req.Now, req.Timezone)
		searchRequest.Competition = scheduleIntent.Competition
		searchRequest.Query = req.Text
		if searchReader, ok := a.scheduleReader.(ScheduleSearchReader); ok {
			if req.ProgressiveSchedule {
				lookupID := "schedule:" + trace.ID
				trace.LookupID = lookupID
				scheduleLookup = &ScheduleLookup{
					ID:            lookupID,
					ParentTraceID: trace.ID,
					MatchID:       req.MatchID,
					UserID:        req.UserID,
					Query:         req.Text,
					Intent:        scheduleIntent,
					Search:        searchRequest,
					ExpiresAt:     trace.CreatedAt.Add(20 * time.Second),
				}
				trace.ToolCalls = append(trace.ToolCalls, ToolCall{
					Name: "schedule.lookup_pending",
					Args: map[string]string{"lookupId": lookupID, "scope": string(scheduleIntent.Scope)},
				})
				trace.Reason = "schedule_lookup_acknowledgement"
				reply = scheduleLookupAcknowledgement(scheduleIntent.Scope)
				break
			}
			trace.ToolCalls = append(trace.ToolCalls, ToolCall{
				Name: "schedule.search",
				Args: scheduleSearchToolArgs(searchRequest),
			})
			result, err := searchReader.Search(ctx, searchRequest)
			if err != nil {
				trace.Error = strings.TrimSpace(err.Error())
				trace.Reason = "schedule_unavailable"
				reply = "赛程源这次没接上，我不先乱报。"
				break
			}
			reply = formatScheduleSearchResult(result, scheduleIntent.Scope)
			break
		}
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "schedule.read_today", Args: map[string]string{"scope": "today"}})
		if a.scheduleReader == nil {
			reply = "今天的赛程我还没拿到，你想查哪个联赛？"
			break
		}
		fixtures, err := a.scheduleReader.TodayFixtures(ctx)
		if err != nil {
			trace.Error = strings.TrimSpace(err.Error())
			trace.Reason = "schedule_unavailable"
			reply = "今天的赛程查询没接上，你想查哪个联赛？"
			break
		}
		reply = formatTodaySchedule(fixtures)
	case IntentEmotionReaction:
		if isGroundedMatchReaction(req.Text) {
			allowRealize = false
			deterministicReason = "deictic_event_grounding"
			events, err := a.tools.RecentEvents(ctx, req.MatchID, 8)
			if err != nil {
				return Response{}, err
			}
			trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "match.search_events", Args: map[string]string{"matchId": req.MatchID, "limit": "8"}})
			var claim FactClaim
			reply, claim, trace.RetrievedEvent = answerDeicticMatchReaction(req.Text, events)
			trace.Claim = &claim
			trace.Reason = "user_event_reference_" + string(claim.Status)
			trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "match.verify_user_claim", Args: map[string]string{"kind": claim.Kind, "status": string(claim.Status)}})
			if claim.Status == ClaimStatusUnverified {
				a.recordObservation(ctx, req, requestTraceID, claim, &trace)
			}
			requiredAnchors = anchorsForEvents(events, trace.RetrievedEvent, reply)
		} else {
			reply = emotionReactionReply(req.Text)
		}
	case IntentPersonalShare:
		reply = personalShareReply(req.Text)
	case IntentSmalltalk:
		reply = smalltalkFallbackReply(req.Text)
	default:
		reply = "这句我没接明白，你换个说法？"
	}
	if intent != IntentPersonalShare && containsMatchFactLanguage(req.Text) && len(requiredAnchors) == 0 {
		allowRealize = false
		if deterministicReason == "policy" {
			deterministicReason = "fact_language_policy"
		}
	}

	recentPhraseHashes := a.recentPhraseHashes(ctx, req.MatchID, req.UserID, allowRealize, &trace)
	if err := a.tools.WriteTrace(ctx, trace); err != nil {
		return Response{}, err
	}
	decision := a.applyDecision(ctx, req, intent, reply, requiredAnchors, recentPhraseHashes, &trace)
	if allowRealize && decision != nil && decision.Speech == nil {
		reply = ""
		trace.Reason = "relationship_chosen_silence"
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{"mode": "silence"}})
	} else if allowRealize && decision != nil && shouldRealizeUserTurn(intent, *decision) {
		reply = reliableFallbackForDecision(req.Text, intent, reply, *decision)
		if a.realizer != nil && decision.Speech != nil {
			reply = a.realizeReply(ctx, req, intent, reply, requiredAnchors, *decision, &trace)
		} else {
			trace.Reason = "realize_fallback_unavailable"
			trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{"mode": "deterministic", "fallback": "realizer_unavailable"}})
		}
	} else {
		trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "response.emit_companion_reply", Args: map[string]string{"mode": "deterministic", "reason": deterministicReason}})
	}
	if decision != nil {
		decision.UsedMemoryIDs = relationshipMemoryIDsUsedByReply(reply, *decision)
		trace.RelationshipDecision = decision
		if effective := relationship.NormalizeTalkativeness(decision.Relationship.Talkativeness); effective != "" {
			trace.Talkativeness = effective
		}
	}
	trace.Output = reply
	trace.LatencyMS = int(time.Since(start).Milliseconds())
	if trace.Reason == "" {
		if !allowRealize && deterministicReason != "policy" {
			trace.Reason = "deterministic_" + deterministicReason
		} else {
			trace.Reason = "deterministic_companion_policy"
		}
	}
	trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "conversation.append_turn", Args: map[string]string{"matchId": req.MatchID, "userId": req.UserID, "roles": "user,qiuqiu"}})
	trace.ToolCalls = append(trace.ToolCalls, ToolCall{Name: "trace.write_decision", Args: map[string]string{"matchId": req.MatchID, "traceId": trace.ID}})
	if err := a.tools.WriteTrace(ctx, trace); err != nil {
		return Response{}, err
	}
	presentation := relationship.PresentationPlan{}
	if decision != nil {
		presentation = decision.Presentation
	}
	return Response{Intent: intent, Reply: reply, Trace: trace, Presentation: presentation, ScheduleLookup: scheduleLookup}, nil
}

func Classify(text string) Intent {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return IntentUnknown
	}
	lower := strings.ToLower(trimmed)
	if containsAny(lower, "把比分改成", "比分改成", "修改比分", "记录进球", "记一条进球") {
		return IntentUnknown
	}
	if isPresenceCheck(lower) {
		return IntentSmalltalk
	}
	if isNonLiteralMatchAside(lower) {
		return IntentSmalltalk
	}
	if isScoreClaim(lower) || isEventClaim(lower) {
		return IntentMatchClaim
	}
	if scoreClaimPattern.FindStringSubmatch(lower) != nil && containsAny(lower, "吗", "么", "是不是", "?", "？") {
		return IntentMatchStatus
	}
	if _, _, ok := classifyTalkativenessCommand(trimmed); ok {
		return IntentControlCommand
	}
	if containsAny(lower, "别说", "少说", "闭嘴", "安静", "别播报") {
		return IntentControlCommand
	}
	if isMatchStatusQuestion(lower) {
		return IntentMatchStatus
	}
	if isScheduleQuestion(lower) {
		return IntentSchedule
	}
	if isCompanionDirectedSmalltalk(lower) {
		return IntentSmalltalk
	}
	if isDisbeliefReaction(lower) {
		return IntentEmotionReaction
	}
	if containsAny(lower, "哈哈", "太激动", "紧张", "上头") || containsMatchReactionCue(lower) {
		return IntentEmotionReaction
	}
	if isRecentGoalScorerQuestion(lower) {
		return IntentRecentEvent
	}
	if isPersonalShare(lower) {
		return IntentPersonalShare
	}
	if containsAny(lower, "进球了吗", "表现", "有没有进球", "有进球") {
		return IntentPlayerQuestion
	}
	if containsAny(lower, "谁助攻", "谁主攻", "助攻", "刚才谁", "上一个", "刚刚") {
		return IntentRecentEvent
	}
	if containsAny(lower, "最新", "刚才", "上一球") && containsAny(lower, "进球", "破门", "比赛") {
		return IntentRecentEvent
	}
	if containsAny(lower, "谁策动", "策动", "谁传的", "谁参与", "那球呢", "然后呢") {
		return IntentFollowUp
	}
	if isGreeting(lower) {
		return IntentSmalltalk
	}
	if isSimpleSocialTurn(lower) {
		return IntentSmalltalk
	}
	return IntentUnknown
}
