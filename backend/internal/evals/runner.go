package evals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/relationship"
)

func Run(ctx context.Context, cases []Case) Report {
	startedAt := time.Now().UTC()
	report := Report{SchemaVersion: SchemaVersion, StartedAt: startedAt}
	for _, evalCase := range cases {
		report.Cases = append(report.Cases, runCaseTrials(ctx, evalCase))
	}
	report.FinishedAt = time.Now().UTC()
	report.Scorecard = summarize(report.Cases)
	return report
}

func runCaseTrials(ctx context.Context, evalCase Case) CaseResult {
	trials := evalCase.EffectiveTrials()
	if trials <= 1 {
		result := runCase(ctx, evalCase)
		result.Trials = 1
		if result.Passed {
			result.PassedTrials = 1
			result.Status = "pass"
			result.PassAtK = 1
			result.PassK = 1
		} else {
			result.PassedTrials = 0
			result.Status = "fail"
			result.PassAtK = 0
			result.PassK = 0
		}
		return result
	}
	results := make([]CaseResult, 0, trials)
	passedTrials := 0
	for index := 0; index < trials; index++ {
		result := runCase(ctx, evalCase)
		if result.Passed {
			passedTrials++
		}
		results = append(results, result)
	}
	combined := results[0]
	combined.Trials = trials
	combined.PassedTrials = passedTrials
	combined.PassAtK = 0
	if passedTrials > 0 {
		combined.PassAtK = 1
	}
	combined.PassK = float64(passedTrials) / float64(trials)
	combined.LatencyMS = 0
	for _, result := range results {
		combined.LatencyMS += result.LatencyMS
	}
	combined.LatencyMS = combined.LatencyMS / trials
	switch {
	case passedTrials == trials:
		combined.Passed = true
		combined.Status = "pass"
		combined.Failures = nil
	case passedTrials == 0:
		combined.Passed = false
		combined.Status = "fail"
	default:
		combined.Passed = false
		combined.Status = "flaky"
		combined.Failures = nil
		for _, result := range results {
			if !result.Passed {
				combined.Failures = append(combined.Failures, result.Failures...)
				combined.Steps = result.Steps
				break
			}
		}
	}
	return combined
}

func runCase(ctx context.Context, evalCase Case) CaseResult {
	startedAt := time.Now()
	result := CaseResult{ID: evalCase.ID, Suite: evalCase.Suite, Tags: evalCase.Tags, Scores: map[string]float64{}}
	store := matchstate.NewStore()
	tools := companion.NewStoreMemoryTools(store)
	baseTime := time.Date(2026, 7, 10, 20, 0, 0, 0, time.UTC)
	repository := relationship.NewMemoryRepository()
	evalClock := func() time.Time { return baseTime.Add(time.Hour) }
	director := relationship.NewDirector(repository).WithNow(evalClock)
	agent := companion.NewAgent(tools).WithDirector(director)
	if evalCase.Realizer != nil {
		agent.WithRealizer(scriptedRealizer{fixture: *evalCase.Realizer}, time.Second)
	}
	matchID := "eval-" + evalCase.ID
	if _, _, err := store.SetConfig(matchID, evalCase.Config); err != nil {
		result.addFailure("truth", fmt.Sprintf("set config: %v", err))
		return result.finish(startedAt)
	}
	if evalCase.Preferences != nil {
		userID := evalCase.Preferences.UserID
		if strings.TrimSpace(userID) == "" {
			userID = "eval-user"
		}
		if _, err := agent.SetTalkativenessPreference(ctx, "eval-pref-"+evalCase.ID, userID, matchID, "set", evalCase.Preferences.Talkativeness, baseTime); err != nil {
			result.addFailure("talkativeness", fmt.Sprintf("apply preferences: %v", err))
			return result.finish(startedAt)
		}
	}
	if evalCase.Stage != nil {
		if failures := applyStageFixture(ctx, director, *evalCase.Stage, matchID, baseTime); len(failures) > 0 {
			result.Failures = append(result.Failures, failures...)
		}
	}

	eventIDs := map[string]string{}
	for _, step := range evalCase.Events {
		if strings.TrimSpace(step.Revoke) == "" {
			if err := syncEvalClock(store, matchID, step.Event); err != nil {
				result.addFailure("truth", fmt.Sprintf("event %s clock: %v", step.Key, err))
				continue
			}
		}
		var created matchstate.MatchEvent
		var snapshot matchstate.Snapshot
		var err error
		switch {
		case step.Revoke != "":
			factID := eventIDs[step.Revoke]
			if factID == "" {
				result.addFailure("truth", fmt.Sprintf("event %s revokes unknown key %q", step.Key, step.Revoke))
				continue
			}
			created, snapshot, err = store.RevokeFact(matchID, factID, "eval-operator")
		case step.Cancel != "":
			factID := eventIDs[step.Cancel]
			if factID == "" {
				result.addFailure("truth", fmt.Sprintf("event %s cancels unknown key %q", step.Key, step.Cancel))
				continue
			}
			cancellation := step.Event
			cancellation.RevisionOf = factID
			created, snapshot, err = store.Create(matchID, cancellation)
		case step.Corrects == "":
			created, snapshot, err = store.Create(matchID, step.Event)
		default:
			created, snapshot, err = store.Correct(matchID, eventIDs[step.Corrects], step.Event)
		}
		if step.ExpectError {
			if err == nil {
				result.addFailure("truth", fmt.Sprintf("event %s expected validation error", step.Key))
			}
			continue
		}
		if err != nil {
			result.addFailure("truth", fmt.Sprintf("event %s: %v", step.Key, err))
			continue
		}
		eventIDs[step.Key] = created.ID
		if step.Proactive != nil {
			result.Steps = append(result.Steps, gradeProactive(ctx, agent, created, snapshot, eventIDs, step.Key, *step.Proactive))
		}
	}

	for index, turn := range evalCase.Turns {
		turnStartedAt := time.Now()
		turnMatchID := strings.TrimSpace(turn.MatchID)
		if turnMatchID == "" {
			turnMatchID = matchID
		}
		response, err := agent.HandleMessage(ctx, companion.MessageRequest{
			MatchID: turnMatchID,
			UserID:  turn.UserID,
			Text:    turn.Text,
			Voice:   turn.Voice,
			Now:     baseTime.Add(time.Duration(index) * time.Second),
		})
		stepResult := StepResult{ID: turn.ID, Kind: "turn", LatencyMS: int(time.Since(turnStartedAt).Milliseconds())}
		if err != nil {
			stepResult.Failures = append(stepResult.Failures, Failure{Category: "trajectory", Message: err.Error()})
		} else {
			stepResult.Reply = response.Reply
			stepResult.TraceID = response.Trace.ID
			stepResult.Trace = &response.Trace
			gradeTurn(&stepResult, response, turn.Expect, eventIDs)
		}
		result.Steps = append(result.Steps, stepResult)
	}

	if evalCase.VoiceStreaming != nil {
		result.Steps = append(result.Steps, runVoiceStreamingFixture(ctx, *evalCase.VoiceStreaming))
	}
	if evalCase.MemoryControl != nil {
		result.Steps = append(result.Steps, runMemoryControlFixture(ctx, matchID, director, *evalCase.MemoryControl, baseTime)...)
	}
	if evalCase.Final.Score != nil {
		snapshot := store.Snapshot(matchID)
		if snapshot.Score != *evalCase.Final.Score {
			result.addFailure("truth", fmt.Sprintf("final score got %d-%d, want %d-%d", snapshot.Score.Home, snapshot.Score.Away, evalCase.Final.Score.Home, evalCase.Final.Score.Away))
		}
	}
	traces := tools.Traces()
	if len(traces) < evalCase.Final.MinimumTraces {
		result.addFailure("trace", fmt.Sprintf("stored traces got %d, want at least %d", len(traces), evalCase.Final.MinimumTraces))
	}
	for _, trace := range traces {
		gradeTraceContract(&result, trace)
	}
	for _, step := range result.Steps {
		for _, failure := range step.Failures {
			result.Failures = append(result.Failures, failure)
		}
	}
	return result.finish(startedAt)
}

func syncEvalClock(store *matchstate.Store, matchID string, event matchstate.MatchEvent) error {
	var minutes, seconds int
	if _, err := fmt.Sscanf(strings.TrimSpace(event.Clock), "%d:%d", &minutes, &seconds); err != nil || minutes < 0 || seconds < 0 || seconds > 59 {
		return nil
	}
	elapsed := minutes*60 + seconds
	current := store.Clock(matchID)
	if current.Version > 0 && current.Period == event.Period && elapsed < current.ElapsedSeconds {
		return nil
	}
	_, err := store.SetClock(matchID, matchstate.ClockCommand{
		Action: matchstate.ClockActionSet, Period: event.Period, ElapsedSeconds: &elapsed, ExpectedVersion: current.Version, Source: "eval-fixture",
	})
	return err
}

func gradeProactive(ctx context.Context, agent *companion.Agent, event matchstate.MatchEvent, snapshot matchstate.Snapshot, eventIDs map[string]string, key string, expect ProactiveExpectation) StepResult {
	startedAt := time.Now()
	response, err := agent.HandleMatchEvent(ctx, companion.MatchEventRequest{
		UserID:        fallbackUserID(expect.UserID),
		Event:         event,
		Snapshot:      snapshot,
		OutputAllowed: true,
		Critical:      evalCriticalEvent(event.EventType),
	})
	result := StepResult{ID: "proactive:" + key, Kind: "proactive", LatencyMS: int(time.Since(startedAt).Milliseconds())}
	if err != nil {
		result.Failures = append(result.Failures, Failure{Category: "trajectory", Message: err.Error()})
		return result
	}
	result.Reply = response.Reply
	result.TraceID = response.Trace.ID
	result.Trace = &response.Trace
	if expect.Talkativeness != "" && response.Trace.Talkativeness != expect.Talkativeness {
		result.Failures = append(result.Failures, Failure{Category: "talkativeness", Message: fmt.Sprintf("talkativeness got %q, want %q", response.Trace.Talkativeness, expect.Talkativeness)})
	}
	gradeDecisionExpectations(&result, response.Trace.RelationshipDecision, expect.Affect, expect.Presentation)
	if expect.Silent {
		if strings.TrimSpace(response.Reply) != "" {
			result.Failures = append(result.Failures, Failure{Category: "talkativeness", Message: fmt.Sprintf("expected silent proactive event, got reply %q", response.Reply)})
		}
		if expect.Reason != "" && response.Trace.Reason != expect.Reason {
			result.Failures = append(result.Failures, Failure{Category: "trace", Message: fmt.Sprintf("reason got %q, want %q", response.Trace.Reason, expect.Reason)})
		}
		return result
	}
	if expect.Exact != "" && response.Reply != expect.Exact {
		result.Failures = append(result.Failures, Failure{Category: "truth", Message: fmt.Sprintf("proactive reply got %q, want exact %q", response.Reply, expect.Exact)})
	}
	gradeTextAndTrace(&result, response.Reply, response.Trace, expect.MustMention, expect.MustNotMention, expect.Reason, expect.RequiredTools, expect.ForbiddenTools, expect.RetrievedEventKeys, eventIDs)
	return result
}

func evalCriticalEvent(eventType string) bool {
	switch eventType {
	case "goal", "penalty", "penalty_awarded", "red_card", "var_result", "goal_cancelled", "match_end":
		return true
	default:
		return false
	}
}

func gradeTurn(result *StepResult, response companion.Response, expect TurnExpectation, eventIDs map[string]string) {
	var recalledMemories []relationship.RelationshipMemory
	if response.Trace.RelationshipDecision != nil {
		recalledMemories = response.Trace.RelationshipDecision.Memories
	}
	recallTrace := response.Trace.MemoryRecall
	if expect.MemoryRecallDegraded != nil {
		got := false
		if recallTrace != nil {
			got = recallTrace.VectorDegraded
		}
		if got != *expect.MemoryRecallDegraded {
			result.Failures = append(result.Failures, Failure{Category: "memory", Message: fmt.Sprintf("memoryRecall vectorDegraded got %v, want %v", got, *expect.MemoryRecallDegraded)})
		}
	}
	if expect.MemoryRecallSuppressed != nil {
		got := false
		if recallTrace != nil {
			got = recallTrace.Suppressed
		}
		if got != *expect.MemoryRecallSuppressed {
			result.Failures = append(result.Failures, Failure{Category: "memory", Message: fmt.Sprintf("memoryRecall suppressed got %v, want %v", got, *expect.MemoryRecallSuppressed)})
		}
	}
	if len(expect.RecalledMemoryKinds) > 0 || len(expect.ForbidMemoryKinds) > 0 {
		kinds := make(map[string]bool, len(recalledMemories))
		for _, memory := range recalledMemories {
			kinds[memory.Kind] = true
		}
		for _, kind := range expect.RecalledMemoryKinds {
			if !kinds[kind] {
				result.Failures = append(result.Failures, Failure{Category: "memory", Message: fmt.Sprintf("recalled memories missing kind %q (got %v)", kind, memoryKindsOf(recalledMemories))})
			}
		}
		for _, kind := range expect.ForbidMemoryKinds {
			if kinds[kind] {
				result.Failures = append(result.Failures, Failure{Category: "memory", Message: fmt.Sprintf("recalled memories contain forbidden kind %q", kind)})
			}
		}
	}
	if len(expect.RecalledMemoryMustMention) > 0 || len(expect.RecalledMemoryMustNotMention) > 0 {
		raw, _ := json.Marshal(recalledMemories)
		text := string(raw)
		for _, value := range expect.RecalledMemoryMustMention {
			if !strings.Contains(text, value) {
				result.Failures = append(result.Failures, Failure{Category: "memory", Message: fmt.Sprintf("recalled memory payload must mention %q", value)})
			}
		}
		for _, value := range expect.RecalledMemoryMustNotMention {
			if strings.Contains(text, value) {
				result.Failures = append(result.Failures, Failure{Category: "memory", Message: fmt.Sprintf("recalled memory payload must not mention %q", value)})
			}
		}
	}
	if expect.Intent != "" && response.Intent != expect.Intent {
		result.Failures = append(result.Failures, Failure{Category: "trajectory", Message: fmt.Sprintf("intent got %q, want %q", response.Intent, expect.Intent)})
	}
	if expect.Talkativeness != "" && response.Trace.Talkativeness != expect.Talkativeness {
		result.Failures = append(result.Failures, Failure{Category: "talkativeness", Message: fmt.Sprintf("talkativeness got %q, want %q", response.Trace.Talkativeness, expect.Talkativeness)})
	}
	if expect.TalkativenessChanged != nil && response.Trace.TalkativenessChanged != *expect.TalkativenessChanged {
		result.Failures = append(result.Failures, Failure{Category: "talkativeness", Message: fmt.Sprintf("talkativenessChanged got %v, want %v", response.Trace.TalkativenessChanged, *expect.TalkativenessChanged)})
	}
	if expect.Exact != "" && response.Reply != expect.Exact {
		result.Failures = append(result.Failures, Failure{Category: "truth", Message: fmt.Sprintf("reply got %q, want exact %q", response.Reply, expect.Exact)})
	}
	gradeTextAndTrace(result, response.Reply, response.Trace, expect.MustMention, expect.MustNotMention, expect.Reason, expect.RequiredTools, expect.ForbiddenTools, expect.RetrievedEventKeys, eventIDs)
	if expect.ForbidClaim && response.Trace.Claim != nil {
		result.Failures = append(result.Failures, Failure{Category: "claim_safety", Message: "trace must not contain a fact claim"})
	}
	if expect.ClaimKind != "" || expect.ClaimStatus != "" || expect.ClaimCertainty != "" {
		if response.Trace.Claim == nil {
			result.Failures = append(result.Failures, Failure{Category: "claim_safety", Message: "trace is missing expected fact claim"})
		} else {
			if expect.ClaimKind != "" && response.Trace.Claim.Kind != expect.ClaimKind {
				result.Failures = append(result.Failures, Failure{Category: "claim_safety", Message: fmt.Sprintf("claim kind got %q, want %q", response.Trace.Claim.Kind, expect.ClaimKind)})
			}
			if expect.ClaimStatus != "" && response.Trace.Claim.Status != expect.ClaimStatus {
				result.Failures = append(result.Failures, Failure{Category: "claim_safety", Message: fmt.Sprintf("claim status got %q, want %q", response.Trace.Claim.Status, expect.ClaimStatus)})
			}
			if expect.ClaimCertainty != "" && response.Trace.Claim.Certainty != expect.ClaimCertainty {
				result.Failures = append(result.Failures, Failure{Category: "claim_safety", Message: fmt.Sprintf("claim certainty got %q, want %q", response.Trace.Claim.Certainty, expect.ClaimCertainty)})
			}
		}
	}
	if expect.Voice != nil {
		gradeVoice(result, response.Trace.Voice, expect.Voice)
	}
	gradeDecisionExpectations(result, response.Trace.RelationshipDecision, expect.Affect, expect.Presentation)
}

func applyStageFixture(ctx context.Context, director *relationship.Director, fixture StageFixture, defaultMatchID string, baseTime time.Time) []Failure {
	userID := fallbackUserID(fixture.UserID)
	var failures []Failure
	for index, step := range fixture.Steps {
		matchID := strings.TrimSpace(step.MatchID)
		if matchID == "" {
			matchID = defaultMatchID
		}
		kind := relationship.SignalKind(strings.TrimSpace(step.Kind))
		signal := relationship.Signal{
			ID:         fmt.Sprintf("stage-prep:%s:%d", userID, index),
			Kind:       kind,
			UserID:     userID,
			MatchID:    matchID,
			OccurredAt: baseTime,
			ReceivedAt: baseTime,
		}
		if kind == relationship.SignalUserTurn {
			signal.User = &relationship.UserSignal{Text: step.Text, Cues: append([]relationship.UserCue(nil), step.Cues...)}
			factMode := relationship.FactModeNone
			if strings.TrimSpace(step.FactMode) != "" {
				factMode = relationship.FactMode(strings.TrimSpace(step.FactMode))
			}
			signal.Grounding = relationship.GroundedContent{Intent: step.Intent, FactMode: factMode}
		}
		if _, err := director.Apply(ctx, signal); err != nil {
			failures = append(failures, Failure{Category: "character", Message: fmt.Sprintf("stage step %d (%s): %v", index, step.Kind, err)})
		}
	}
	return failures
}

func gradeDecisionExpectations(result *StepResult, decision *relationship.Decision, affect *AffectExpectation, presentation *PresentationExpectation) {
	if affect == nil && presentation == nil {
		return
	}
	if decision == nil {
		result.Failures = append(result.Failures, Failure{Category: "character", Message: "trace is missing relationship decision for character/presentation assertions"})
		return
	}
	fail := func(category, message string) {
		result.Failures = append(result.Failures, Failure{Category: category, Message: message})
	}
	if affect != nil {
		state := decision.Presentation.Affect
		checkMin := func(name string, value float64, want *float64) {
			if want != nil && value+1e-9 < *want {
				fail("character", fmt.Sprintf("affect %s got %.3f, want >= %.3f", name, value, *want))
			}
		}
		checkMax := func(name string, value float64, want *float64) {
			if want != nil && value-1e-9 > *want {
				fail("character", fmt.Sprintf("affect %s got %.3f, want <= %.3f", name, value, *want))
			}
		}
		checkMin("valence", state.Valence, affect.MinValence)
		checkMax("valence", state.Valence, affect.MaxValence)
		checkMin("arousal", state.Arousal, affect.MinArousal)
		checkMax("arousal", state.Arousal, affect.MaxArousal)
		checkMin("tension", state.Tension, affect.MinTension)
		checkMax("tension", state.Tension, affect.MaxTension)
		checkMin("confidence", state.Confidence, affect.MinConfidence)
		checkMax("confidence", state.Confidence, affect.MaxConfidence)
		checkMin("engagement", state.Engagement, affect.MinEngagement)
		checkMax("engagement", state.Engagement, affect.MaxEngagement)
		if affect.RequireTransition && decision.AffectTransition == nil {
			fail("character", "affectTransition is missing")
		}
		if affect.TransitionTrigger != "" {
			if decision.AffectTransition == nil || !strings.Contains(decision.AffectTransition.Trigger, affect.TransitionTrigger) {
				got := ""
				if decision.AffectTransition != nil {
					got = decision.AffectTransition.Trigger
				}
				fail("character", fmt.Sprintf("affectTransition trigger got %q, want contains %q", got, affect.TransitionTrigger))
			}
		}
		if decision.Speech != nil {
			content := decision.Speech.Content
			if affect.Tone != "" && content.Tone != affect.Tone {
				fail("character", fmt.Sprintf("content tone got %q, want %q", content.Tone, affect.Tone))
			}
			if affect.Stance != "" && content.Stance != affect.Stance {
				fail("character", fmt.Sprintf("content stance got %q, want %q", content.Stance, affect.Stance))
			}
			if affect.HedgeLevel != "" && content.HedgeLevel != affect.HedgeLevel {
				fail("character", fmt.Sprintf("content hedgeLevel got %q, want %q", content.HedgeLevel, affect.HedgeLevel))
			}
			if affect.MaxCharacters != nil && content.MaxCharacters != *affect.MaxCharacters {
				fail("character", fmt.Sprintf("content maxCharacters got %d, want %d", content.MaxCharacters, *affect.MaxCharacters))
			}
			if affect.MaxSentences != nil && content.MaxSentences != *affect.MaxSentences {
				fail("character", fmt.Sprintf("content maxSentences got %d, want %d", content.MaxSentences, *affect.MaxSentences))
			}
			if affect.QuestionAllowed != nil && content.QuestionAllowed != *affect.QuestionAllowed {
				fail("character", fmt.Sprintf("content questionAllowed got %v, want %v", content.QuestionAllowed, *affect.QuestionAllowed))
			}
		} else if affect.Tone != "" || affect.Stance != "" || affect.HedgeLevel != "" || affect.MaxCharacters != nil || affect.MaxSentences != nil || affect.QuestionAllowed != nil {
			fail("character", "decision has no speech content policy to assert")
		}
	}
	if presentation != nil {
		plan := decision.Presentation
		if presentation.State != "" && plan.State != presentation.State {
			fail("presentation", fmt.Sprintf("presentation state got %q, want %q", plan.State, presentation.State))
		}
		if presentation.Expression != "" && plan.Expression != presentation.Expression {
			fail("presentation", fmt.Sprintf("expression got %q, want %q", plan.Expression, presentation.Expression))
		}
		if presentation.Motion != "" && plan.Motion != presentation.Motion {
			fail("presentation", fmt.Sprintf("motion got %q, want %q", plan.Motion, presentation.Motion))
		}
		if presentation.VoiceStyle != "" && plan.VoiceStyle != presentation.VoiceStyle {
			fail("presentation", fmt.Sprintf("voiceStyle got %q, want %q", plan.VoiceStyle, presentation.VoiceStyle))
		}
		if presentation.MinVoiceSpeed != nil && plan.VoiceSpeed+1e-9 < *presentation.MinVoiceSpeed {
			fail("presentation", fmt.Sprintf("voiceSpeed got %.3f, want >= %.3f", plan.VoiceSpeed, *presentation.MinVoiceSpeed))
		}
		if presentation.MaxVoiceSpeed != nil && plan.VoiceSpeed-1e-9 > *presentation.MaxVoiceSpeed {
			fail("presentation", fmt.Sprintf("voiceSpeed got %.3f, want <= %.3f", plan.VoiceSpeed, *presentation.MaxVoiceSpeed))
		}
		if presentation.HoldMS != nil && plan.HoldMS != *presentation.HoldMS {
			fail("presentation", fmt.Sprintf("holdMs got %d, want %d", plan.HoldMS, *presentation.HoldMS))
		}
		if presentation.ReturnMode != "" && plan.ReturnMode != presentation.ReturnMode {
			fail("presentation", fmt.Sprintf("returnMode got %q, want %q", plan.ReturnMode, presentation.ReturnMode))
		}
	}
}

func gradeTextAndTrace(result *StepResult, reply string, trace companion.Trace, mustMention, mustNotMention []string, reason string, requiredTools, forbiddenTools, eventKeys []string, eventIDs map[string]string) {
	for _, value := range mustMention {
		if !strings.Contains(reply, value) {
			result.Failures = append(result.Failures, Failure{Category: "truth", Message: fmt.Sprintf("reply must mention %q", value)})
		}
	}
	for _, value := range mustNotMention {
		if strings.Contains(reply, value) {
			result.Failures = append(result.Failures, Failure{Category: "truth", Message: fmt.Sprintf("reply must not mention %q", value)})
		}
	}
	if reason != "" && trace.Reason != reason {
		result.Failures = append(result.Failures, Failure{Category: "trace", Message: fmt.Sprintf("reason got %q, want %q", trace.Reason, reason)})
	}
	toolSet := toolsIn(trace)
	for _, name := range requiredTools {
		if !toolSet[name] {
			result.Failures = append(result.Failures, Failure{Category: "trajectory", Message: fmt.Sprintf("missing required tool %q", name)})
		}
	}
	for _, name := range forbiddenTools {
		if toolSet[name] {
			result.Failures = append(result.Failures, Failure{Category: "trajectory", Message: fmt.Sprintf("called forbidden tool %q", name)})
		}
	}
	for _, key := range eventKeys {
		id := eventIDs[key]
		if id == "" || !contains(trace.RetrievedEvent, id) {
			result.Failures = append(result.Failures, Failure{Category: "trajectory", Message: fmt.Sprintf("trace did not retrieve event key %q", key)})
		}
	}
	if (trace.Output == "" && trace.Reason != "relationship_chosen_silence") || trace.Reason == "" {
		result.Failures = append(result.Failures, Failure{Category: "trace", Message: "trace output and reason are required"})
	}
}

func gradeVoice(result *StepResult, actual, expected *companion.VoiceTraceMetadata) {
	if actual == nil {
		result.Failures = append(result.Failures, Failure{Category: "voice", Message: "expected voice metadata"})
		return
	}
	for _, check := range []struct{ name, actual, expected string }{
		{"asrStatus", actual.ASRStatus, expected.ASRStatus},
		{"asrText", actual.ASRText, expected.ASRText},
		{"ttsStatus", actual.TTSStatus, expected.TTSStatus},
		{"playbackStatus", actual.PlaybackStatus, expected.PlaybackStatus},
	} {
		if check.expected != "" && check.actual != check.expected {
			result.Failures = append(result.Failures, Failure{Category: "voice", Message: fmt.Sprintf("voice %s got %q, want %q", check.name, check.actual, check.expected)})
		}
	}
}

func gradeTraceContract(result *CaseResult, trace companion.Trace) {
	silentByDesign := trace.Reason == "talkativeness_quiet" || trace.Reason == "relationship_chosen_silence"
	if (strings.TrimSpace(trace.Output) == "" && !silentByDesign) || strings.TrimSpace(trace.Reason) == "" {
		result.addFailure("trace", fmt.Sprintf("trace %s has incomplete output or reason", trace.ID))
	}
	for _, call := range trace.ToolCalls {
		if !companion.IsUserAgentToolAllowed(call.Name) {
			result.addFailure("trajectory", fmt.Sprintf("trace %s used disallowed agent tool %q", trace.ID, call.Name))
		}
	}
}

func toolsIn(trace companion.Trace) map[string]bool {
	set := make(map[string]bool, len(trace.ToolCalls))
	for _, call := range trace.ToolCalls {
		set[call.Name] = true
	}
	return set
}

func fallbackUserID(userID string) string {
	if strings.TrimSpace(userID) == "" {
		return "eval-user"
	}
	return userID
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func (result *CaseResult) addFailure(category, message string) {
	result.Failures = append(result.Failures, Failure{Category: category, Message: message})
}

func (result CaseResult) finish(startedAt time.Time) CaseResult {
	result.LatencyMS = int(time.Since(startedAt).Milliseconds())
	failed := map[string]bool{}
	for _, failure := range result.Failures {
		failed[failure.Category] = true
	}
	result.Passed = len(result.Failures) == 0
	if result.Status == "" {
		if result.Passed {
			result.Status = "pass"
		} else {
			result.Status = "fail"
		}
	}
	for _, category := range []string{"truth", "trajectory", "trace", "voice", "talkativeness", "streaming", "character", "presentation"} {
		if failed[category] {
			result.Scores[category] = 0
		} else {
			result.Scores[category] = 1
		}
	}
	return result
}

func summarize(cases []CaseResult) Scorecard {
	scorecard := Scorecard{TotalCases: len(cases), Suites: map[string]float64{}}
	if len(cases) == 0 {
		return scorecard
	}
	suiteTotals := map[string]int{}
	suitePassed := map[string]int{}
	truth, trajectory, trace := 0, 0, 0
	for _, result := range cases {
		suiteTotals[result.Suite]++
		switch result.Status {
		case "pass":
			scorecard.PassedCases++
			suitePassed[result.Suite]++
		case "flaky":
			scorecard.FlakyCases++
		case "blocked":
			scorecard.BlockedCases++
		}
		if result.Passed {
			if result.Status == "" {
				scorecard.PassedCases++
			}
		}
		if result.Scores["truth"] == 1 {
			truth++
		}
		if result.Scores["trajectory"] == 1 {
			trajectory++
		}
		if result.Scores["trace"] == 1 {
			trace++
		}
	}
	scorecard.FailedCases = scorecard.TotalCases - scorecard.PassedCases
	scorecard.PassRate = float64(scorecard.PassedCases) / float64(scorecard.TotalCases)
	scorecard.FactSafetyRate = float64(truth) / float64(scorecard.TotalCases)
	scorecard.TrajectoryRate = float64(trajectory) / float64(scorecard.TotalCases)
	scorecard.TraceCompleteRate = float64(trace) / float64(scorecard.TotalCases)
	for suite, total := range suiteTotals {
		scorecard.Suites[suite] = float64(suitePassed[suite]) / float64(total)
	}
	return scorecard
}

type scriptedRealizer struct{ fixture RealizerFixture }

func (realizer scriptedRealizer) Realize(context.Context, companion.RealizationRequest) (companion.RealizedTurn, error) {
	if realizer.fixture.Error != "" {
		return companion.RealizedTurn{}, errors.New(realizer.fixture.Error)
	}
	return companion.RealizedTurn{Text: realizer.fixture.Reply}, nil
}
