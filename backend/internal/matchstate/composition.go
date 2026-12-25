package matchstate

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Composition owns process and grouping. FormalOutcome belongs to the fact
// ledger; current composition reads resolve the references from those facts.
type Actor struct {
	Kind   string `json:"kind"`
	State  string `json:"state"`
	Name   string `json:"name,omitempty"`
	TeamID string `json:"teamId,omitempty"`
}
type ActionResult struct {
	Main            string `json:"main"`
	BallDestination string `json:"ballDestination,omitempty"`
	Possession      string `json:"possession,omitempty"`
}
type FootballAction struct {
	ID               string       `json:"id"`
	Kind             string       `json:"kind"`
	TeamID           string       `json:"teamId"`
	Actors           []Actor      `json:"actors"`
	TargetActionID   string       `json:"targetActionId,omitempty"`
	Target           *Actor       `json:"target,omitempty"`
	Relation         string       `json:"relation,omitempty"`
	Result           ActionResult `json:"result"`
	Area             string       `json:"area,omitempty"`
	Methods          []string     `json:"methods,omitempty"`
	Clock            string       `json:"clock,omitempty"`
	Note             string       `json:"note,omitempty"`
	EvaluationTags   []string     `json:"evaluationTags,omitempty"`
	EvaluationReason string       `json:"evaluationReason,omitempty"`
}
type Assist struct {
	State  string `json:"state"`
	Player *Actor `json:"player,omitempty"`
}
type GoalOutcome struct {
	Attribution       string `json:"attribution"`
	Scorer            Actor  `json:"scorer"`
	Assist            Assist `json:"assist"`
	CalibrationFactID string `json:"calibrationFactId,omitempty"`
}
type Calibration struct {
	Before Score  `json:"before"`
	After  Score  `json:"after"`
	Reason string `json:"reason"`
}
type OutcomeParticipant struct {
	Role  string `json:"role"`
	Actor Actor  `json:"actor"`
}
type FormalOutcome struct {
	ID            string               `json:"id"`
	FactID        string               `json:"factId,omitempty"`
	FactRevision  int                  `json:"factRevision,omitempty"`
	Kind          string               `json:"kind"`
	ActionIDs     []string             `json:"actionIds,omitempty"`
	LinkedEventID string               `json:"linkedEventId,omitempty"`
	TeamID        string               `json:"teamId,omitempty"`
	Participants  []OutcomeParticipant `json:"participants,omitempty"`
	Ruling        string               `json:"ruling"`
	Review        string               `json:"review"`
	Verification  string               `json:"verification"`
	Source        string               `json:"source"`
	Description   string               `json:"description"`
	Goal          *GoalOutcome         `json:"goal,omitempty"`
	Calibration   *Calibration         `json:"calibration,omitempty"`
	Detail        string               `json:"detail,omitempty"`
	Advantage     bool                 `json:"advantage,omitempty"`
	Substitution  *Substitution        `json:"substitution,omitempty"`
	TacticalState *TacticalState       `json:"tacticalState,omitempty"`
	ShootoutKick  *ShootoutKick        `json:"shootoutKick,omitempty"`
}
type Substitution struct {
	ID           string `json:"id"`
	FactID       string `json:"factId,omitempty"`
	FactRevision int    `json:"factRevision,omitempty"`
	TeamID       string `json:"teamId"`
	Off          Actor  `json:"off"`
	On           Actor  `json:"on"`
	Clock        string `json:"clock,omitempty"`
	Reason       string `json:"reason,omitempty"`
	Source       string `json:"source,omitempty"`
}
type TacticalState struct {
	ID           string `json:"id"`
	FactID       string `json:"factId,omitempty"`
	FactRevision int    `json:"factRevision,omitempty"`
	TeamID       string `json:"teamId"`
	Kind         string `json:"kind"`
	Content      string `json:"content"`
	StartClock   string `json:"startClock"`
	EndClock     string `json:"endClock,omitempty"`
	EndsStateID  string `json:"endsStateId,omitempty"`
	Source       string `json:"source,omitempty"`
}
type ShootoutKick struct {
	ID                string `json:"id"`
	FactID            string `json:"factId,omitempty"`
	FactRevision      int    `json:"factRevision,omitempty"`
	OpportunityID     string `json:"opportunityId"`
	TeamID            string `json:"teamId"`
	KickNumber        int    `json:"kickNumber"`
	AttemptNumber     int    `json:"attemptNumber"`
	Kicker            Actor  `json:"kicker"`
	Goalkeeper        Actor  `json:"goalkeeper"`
	Result            string `json:"result"`
	Ruling            string `json:"ruling"`
	PreviousAttemptID string `json:"previousAttemptId,omitempty"`
}
type CompositionResponse struct {
	Mode              string `json:"mode"`
	Intensity         int    `json:"intensity"`
	RecommendedAction string `json:"recommendedAction"`
	ManualText        string `json:"manualText"`
	Override          bool   `json:"override,omitempty"`
}
type Composition struct {
	ID             string              `json:"id"`
	MatchID        string              `json:"matchId"`
	Revision       int                 `json:"revision"`
	Status         string              `json:"status"`
	Period         string              `json:"period"`
	Clock          string              `json:"clock"`
	ClockUnknown   bool                `json:"clockUnknown,omitempty"`
	EndClock       string              `json:"endClock,omitempty"`
	Title          string              `json:"title"`
	Description    string              `json:"description"`
	Source         string              `json:"source"`
	SourceDetail   string              `json:"sourceDetail"`
	LinkedEventIDs []string            `json:"linkedEventIds,omitempty"`
	Actions        []FootballAction    `json:"actions"`
	Outcomes       []FormalOutcome     `json:"outcomes"`
	Substitutions  []Substitution      `json:"substitutions"`
	TacticalStates []TacticalState     `json:"tacticalStates"`
	ShootoutKicks  []ShootoutKick      `json:"shootoutKicks"`
	Response       CompositionResponse `json:"response"`
	CreatedAt      string              `json:"createdAt"`
	UpdatedAt      string              `json:"updatedAt"`
}
type CompositionCommand struct {
	CommandID                string      `json:"commandId"`
	ExpectedRevision         int         `json:"expectedRevision"`
	ExpectedMatchFactVersion int64       `json:"expectedMatchFactVersion"`
	OperatorID               string      `json:"operatorId"`
	Mode                     string      `json:"mode"`
	Reason                   string      `json:"reason"`
	Composition              Composition `json:"composition"`
}
type CompositionPublication struct {
	ID                  string      `json:"id"`
	CompositionID       string      `json:"compositionId"`
	CompositionRevision int         `json:"compositionRevision"`
	MatchID             string      `json:"matchId"`
	ResponseMode        string      `json:"responseMode"`
	Kind                string      `json:"kind"`
	Composition         Composition `json:"composition"`
	FactIDs             []string    `json:"factIds"`
	Snapshot            Snapshot    `json:"snapshot"`
}
type CompositionResult struct {
	Composition      Composition             `json:"composition"`
	Snapshot         Snapshot                `json:"snapshot"`
	MatchFactVersion int64                   `json:"matchFactVersion"`
	Warnings         []string                `json:"warnings"`
	Publication      *CompositionPublication `json:"publication,omitempty"`
	Replayed         bool                    `json:"replayed,omitempty"`
}
type CompositionRepository interface {
	PreviewComposition(context.Context, string, CompositionCommand) (CompositionResult, error)
	PublishComposition(context.Context, string, CompositionCommand) (CompositionResult, error)
	Compositions(context.Context, string) ([]Composition, int64, error)
	Composition(context.Context, string, string) (Composition, error)
	CompositionHistory(context.Context, string, string) ([]Composition, error)
}
type compositionReceipt struct {
	Hash   string
	Result CompositionResult
}
type compositionState struct {
	Records  map[string][]Composition
	Commands map[string]compositionReceipt
	Version  int64
}

func newCompositionState() *compositionState {
	return &compositionState{Records: map[string][]Composition{}, Commands: map[string]compositionReceipt{}}
}
func cloneJSON[T any](v T) T {
	b, _ := json.Marshal(v)
	var out T
	_ = json.Unmarshal(b, &out)
	return out
}
func commandHash(cmd CompositionCommand) string {
	b, _ := json.Marshal(cmd)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func compositionVersion(events []MatchEvent, state *compositionState) int64 {
	v := state.Version
	for _, e := range events {
		if e.RecordedSequence > v {
			v = e.RecordedSequence
		}
	}
	return v
}

var footballKinds = strings.Fields("receive pass carry dribble shoot run screen feint dummy press mark double_team recover tackle intercept block clear save come_out claim punch distribute duel aerial_duel slide_tackle hold push hand_contact other")

func includes(values []string, v string) bool {
	for _, x := range values {
		if x == v {
			return true
		}
	}
	return false
}
func compositionError(message string) error { return fmt.Errorf("%w: %s", ErrInvalid, message) }
func validActor(a Actor, team string) error {
	if !includes([]string{"player", "players", "team", "unknown"}, a.Kind) || !includes([]string{"known", "unknown", "none", "not_applicable"}, a.State) {
		return compositionError("人员类型或核实状态无效")
	}
	if a.State == "known" && a.Kind == "player" && strings.TrimSpace(a.Name) == "" {
		return compositionError("已知球员需要姓名")
	}
	if a.State == "known" && a.Kind == "unknown" {
		return compositionError("已知人员不能使用未知类型")
	}
	if a.TeamID != "" && a.TeamID != "home" && a.TeamID != "away" {
		return compositionError("人员球队无效")
	}
	if team != "" && a.TeamID != "" && a.TeamID != team {
		return compositionError("同组人员须属于同一球队")
	}
	return nil
}
func validateComposition(c Composition) ([]string, error) {
	warnings := []string{}
	if c.ID == "" || !validClockPeriod(c.Period) {
		return nil, compositionError("事件 ID 和发生阶段不能为空")
	}
	if c.ClockUnknown {
		warnings = append(warnings, "事件发生时间待核实")
		if c.EndClock != "" {
			if _, err := parseCompositionClock(c.EndClock); err != nil {
				return nil, err
			}
		}
	} else {
		if err := validateTimeRange(c.Clock, c.EndClock); err != nil {
			return nil, err
		}
	}
	if c.Response.Intensity < 1 || c.Response.Intensity > 5 || !includes([]string{"auto", "facts_only", "manual"}, c.Response.Mode) {
		return nil, compositionError("请核对强度和球伴处理方式")
	}
	if c.Response.Mode == "manual" && strings.TrimSpace(c.Response.ManualText) == "" {
		return nil, compositionError("人工话术不能为空")
	}
	ids := map[string]bool{}
	for _, a := range c.Actions {
		if a.ID == "" || ids[a.ID] || !includes(footballKinds, a.Kind) {
			return nil, compositionError("动作 ID 重复或动作类型无效")
		}
		ids[a.ID] = true
	}
	for _, a := range c.Actions {
		if a.TeamID != "home" && a.TeamID != "away" {
			return nil, compositionError("动作需要所属球队")
		}
		if len(a.Actors) == 0 {
			return nil, compositionError("动作需要人员或显式待核实")
		}
		for _, p := range a.Actors {
			if err := validActor(p, a.TeamID); err != nil {
				return nil, err
			}
		}
		if a.TargetActionID != "" && (!ids[a.TargetActionID] || a.TargetActionID == a.ID) {
			return nil, compositionError("关联动作不存在或关联自身")
		}
		if a.TargetActionID != "" && !includes([]string{"precedes", "follows", "simultaneous", "targets"}, a.Relation) {
			return nil, compositionError("请选择动作关系")
		}
		if a.Clock != "" {
			if _, err := parseCompositionClock(a.Clock); err != nil {
				return nil, err
			}
		}
		if a.Target != nil {
			if err := validActor(*a.Target, ""); err != nil {
				return nil, err
			}
		}
		if a.Kind == "other" && strings.TrimSpace(a.Note) == "" {
			return nil, compositionError("其他动作需要说明")
		}
		if err := validateActionResult(a); err != nil {
			return nil, err
		}
	}
	// Ordering edges must remain acyclic; simultaneous/targets edges aren't order.
	edges := map[string][]string{}
	for _, a := range c.Actions {
		if a.Relation == "follows" {
			edges[a.ID] = append(edges[a.ID], a.TargetActionID)
		} else if a.Relation == "precedes" {
			edges[a.TargetActionID] = append(edges[a.TargetActionID], a.ID)
		}
	}
	visiting, done := map[string]bool{}, map[string]bool{}
	var cycle func(string) bool
	cycle = func(id string) bool {
		if visiting[id] {
			return true
		}
		if done[id] {
			return false
		}
		visiting[id] = true
		for _, next := range edges[id] {
			if cycle(next) {
				return true
			}
		}
		visiting[id] = false
		done[id] = true
		return false
	}
	for id := range edges {
		if cycle(id) {
			return nil, compositionError("动作先后关系形成循环")
		}
	}
	seen := map[string]bool{}
	goals := 0
	for _, o := range allCompositionOutcomes(c) {
		if o.ID == "" || seen[o.ID] {
			return nil, compositionError("结果 ID 重复")
		}
		seen[o.ID] = true
		if !includes([]string{"goal", "foul", "restart", "discipline", "injury", "review", "phase", "score_calibration", "other", "substitution", "tactical_state", "shootout_kick"}, o.Kind) || !includes([]string{"valid", "invalid", "pending"}, o.Ruling) || !includes([]string{"none", "checking", "complete"}, o.Review) || !includes([]string{"confirmed", "partial", "unknown"}, o.Verification) {
			return nil, compositionError("请核对结果类型、判定、复核与核实状态")
		}
		if err := validateFormalOutcomePayload(o); err != nil {
			return nil, err
		}
		for _, id := range o.ActionIDs {
			if !ids[id] {
				return nil, compositionError("结果引用不存在的动作")
			}
		}
		if o.Verification != "confirmed" {
			warnings = append(warnings, o.ID+"：部分细节待核实")
		}
		for _, p := range o.Participants {
			if err := validActor(p.Actor, ""); err != nil {
				return nil, err
			}
		}
		if o.Kind == "goal" {
			if o.TeamID != "home" && o.TeamID != "away" || o.Goal == nil {
				return nil, compositionError("进球需要得分队和归属")
			}
			g := o.Goal
			if !includes([]string{"normal", "own_goal", "unknown"}, g.Attribution) || !includes([]string{"unknown", "none", "known"}, g.Assist.State) {
				return nil, compositionError("进球归属或助攻状态无效")
			}
			scorerTeam := o.TeamID
			if g.Attribution == "own_goal" {
				if scorerTeam == "home" {
					scorerTeam = "away"
				} else {
					scorerTeam = "home"
				}
			}
			if err := validateSinglePlayerActor(g.Scorer, scorerTeam); err != nil {
				return nil, err
			}
			if g.Assist.State == "known" {
				if g.Assist.Player == nil || g.Assist.Player.State != "known" || g.Assist.Player.Kind != "player" {
					return nil, compositionError("正式助攻需确认一名球员")
				}
				if err := validActor(*g.Assist.Player, o.TeamID); err != nil {
					return nil, err
				}
				if g.Assist.Player.Name == g.Scorer.Name && g.Scorer.State == "known" {
					return nil, compositionError("射手不能助攻自己")
				}
			}
			if g.Attribution == "own_goal" && g.Assist.State == "known" {
				return nil, compositionError("乌龙进球不能登记正式助攻；前序传球请录入动作")
			}
			if o.Ruling == "valid" {
				goals++
			}
		}
		if o.Kind == "score_calibration" && (o.Calibration == nil || strings.TrimSpace(o.Source) == "" || strings.TrimSpace(o.Calibration.Reason) == "" || o.Calibration.After.Home < 0 || o.Calibration.After.Away < 0) {
			return nil, compositionError("比分校准需要来源、原因和非负比分")
		}
		if o.Substitution != nil {
			p := o.Substitution
			if p.TeamID != "home" && p.TeamID != "away" {
				return nil, compositionError("换人需要球队")
			}
			if err := validateSinglePlayerActor(p.Off, p.TeamID); err != nil {
				return nil, err
			}
			if err := validateSinglePlayerActor(p.On, p.TeamID); err != nil {
				return nil, err
			}
			if p.Off.State == "known" && p.Off.Name == p.On.Name {
				return nil, compositionError("上下场不能是同一人")
			}
		}
		if o.TacticalState != nil {
			p := o.TacticalState
			if p.TeamID != "home" && p.TeamID != "away" || p.Kind == "" || p.Content == "" || p.StartClock == "" {
				return nil, compositionError("战术状态需要球队、类型、内容和开始时间")
			}
			if err := validateTimeRange(p.StartClock, p.EndClock); err != nil {
				return nil, err
			}
			if p.EndsStateID != "" && p.EndClock == "" {
				return nil, compositionError("结束既有战术状态需要结束时间")
			}
		}
		if o.ShootoutKick != nil {
			if c.Period != "shootout" {
				return nil, compositionError("点球大战主罚只能登记在点球大战阶段")
			}
			p := o.ShootoutKick
			if p.OpportunityID == "" || p.KickNumber < 1 || p.AttemptNumber < 1 || !includes([]string{"scored", "missed", "saved", "pending"}, p.Result) || !includes([]string{"valid", "invalid", "pending"}, p.Ruling) {
				return nil, compositionError("点球机会、尝试或结果无效")
			}
			if p.TeamID != "home" && p.TeamID != "away" {
				return nil, compositionError("主罚需要球队")
			}
			opponent := "away"
			if p.TeamID == "away" {
				opponent = "home"
			}
			if err := validateSinglePlayerActor(p.Kicker, p.TeamID); err != nil {
				return nil, err
			}
			if err := validateSinglePlayerActor(p.Goalkeeper, opponent); err != nil {
				return nil, err
			}
		}
	}
	if goals > 1 {
		return nil, compositionError("一段连续攻防最多一个有效进球")
	}
	if len(c.Actions)+len(allCompositionOutcomes(c)) == 0 {
		return nil, compositionError("请添加动作或正式结果")
	}
	return warnings, nil
}
func parseCompositionClock(v string) (int, error) {
	if !regexp.MustCompile(`^\d{1,3}:[0-5]\d$`).MatchString(v) {
		return 0, compositionError("时间格式应为分:秒")
	}
	parts := strings.Split(v, ":")
	m, _ := strconv.Atoi(parts[0])
	s, _ := strconv.Atoi(parts[1])
	if m > 360 {
		return 0, compositionError("事件时间超过六小时")
	}
	return m*60 + s, nil
}
func allCompositionOutcomes(c Composition) []FormalOutcome {
	out := append([]FormalOutcome{}, c.Outcomes...)
	for _, p := range c.Substitutions {
		x := p
		out = append(out, FormalOutcome{ID: p.ID, FactID: p.FactID, FactRevision: p.FactRevision, Kind: "substitution", TeamID: p.TeamID, Ruling: "valid", Review: "none", Verification: "confirmed", Source: p.Source, Substitution: &x})
	}
	for _, p := range c.TacticalStates {
		x := p
		out = append(out, FormalOutcome{ID: p.ID, FactID: p.FactID, FactRevision: p.FactRevision, Kind: "tactical_state", TeamID: p.TeamID, Ruling: "valid", Review: "none", Verification: "confirmed", Source: p.Source, TacticalState: &x})
	}
	for _, p := range c.ShootoutKicks {
		x := p
		out = append(out, FormalOutcome{ID: p.ID, FactID: p.FactID, FactRevision: p.FactRevision, Kind: "shootout_kick", TeamID: p.TeamID, Ruling: p.Ruling, Review: "none", Verification: "partial", ShootoutKick: &x})
	}
	return out
}
func withOutcomeReferences(c Composition, values []FormalOutcome) Composition {
	byID := map[string]FormalOutcome{}
	for _, o := range values {
		byID[o.ID] = o
	}
	for i := range c.Outcomes {
		c.Outcomes[i] = byID[c.Outcomes[i].ID]
	}
	for i := range c.Substitutions {
		o := byID[c.Substitutions[i].ID]
		if o.Substitution != nil {
			c.Substitutions[i] = *o.Substitution
		}
		c.Substitutions[i].FactID = o.FactID
		c.Substitutions[i].FactRevision = o.FactRevision
	}
	for i := range c.TacticalStates {
		o := byID[c.TacticalStates[i].ID]
		if o.TacticalState != nil {
			c.TacticalStates[i] = *o.TacticalState
		}
		c.TacticalStates[i].FactID = o.FactID
		c.TacticalStates[i].FactRevision = o.FactRevision
	}
	for i := range c.ShootoutKicks {
		o := byID[c.ShootoutKicks[i].ID]
		if o.ShootoutKick != nil {
			c.ShootoutKicks[i] = *o.ShootoutKick
		}
		c.ShootoutKicks[i].FactID = o.FactID
		c.ShootoutKicks[i].FactRevision = o.FactRevision
	}
	return c
}

// buildComposition is shared by preview, in-memory commit and SQL commit.
// It only returns a new event slice; validation never mutates the input.
func buildComposition(matchID string, cmd CompositionCommand, old Composition, events []MatchEvent, config MatchConfig, clock MatchClock, version int64, now time.Time) (CompositionResult, []MatchEvent, error) {
	c := cloneJSON(cmd.Composition)
	normalizeCompositionPayloads(&c)
	c.MatchID = matchID
	if cmd.CommandID == "" || cmd.OperatorID == "" || matchID == "" {
		return CompositionResult{}, nil, compositionError("命令与操作者身份不能为空")
	}
	if cmd.ExpectedRevision != old.Revision || cmd.ExpectedMatchFactVersion != version {
		return CompositionResult{}, nil, fmt.Errorf("%w: 编排或比赛事实版本已变更，请重新核对", ErrConflict)
	}
	if cmd.Mode != "publish" && cmd.Mode != "candidate" && cmd.Mode != "revoke" {
		return CompositionResult{}, nil, compositionError("发布模式无效")
	}
	if old.Revision > 0 && strings.TrimSpace(cmd.Reason) == "" {
		return CompositionResult{}, nil, compositionError("修订需要原因")
	}
	if old.Status == "published" && cmd.Mode == "candidate" {
		return CompositionResult{}, nil, compositionError("已发布事件不能退回候选；请发布更正或撤销")
	}
	warnings, err := validateComposition(c)
	if err != nil {
		return CompositionResult{}, nil, err
	}
	c.Revision = old.Revision + 1
	c.CreatedAt = old.CreatedAt
	if c.CreatedAt == "" {
		c.CreatedAt = now.UTC().Format(time.RFC3339Nano)
	}
	c.UpdatedAt = now.UTC().Format(time.RFC3339Nano)
	c.Status = "published"
	if cmd.Mode == "candidate" {
		c.Status = "candidate"
	} else if cmd.Mode == "revoke" {
		c.Status = "revoked"
	}
	next := cloneJSON(events)
	newOut := allCompositionOutcomes(c)
	oldOut := allCompositionOutcomes(old)
	oldByID := map[string]FormalOutcome{}
	for _, o := range oldOut {
		oldByID[o.ID] = o
	}
	for _, o := range oldOut {
		found := false
		for _, n := range newOut {
			if n.ID == o.ID {
				found = true
			}
		}
		if !found {
			o.Ruling = "invalid"
			newOut = append(newOut, o)
		}
	}
	nextSeq := version
	changedIDs := []string{}
	major := false
	for i := range newOut {
		o := &newOut[i]
		previous, exists := oldByID[o.ID]
		if !exists && o.FactID != "" {
			return CompositionResult{}, nil, compositionError("新增结果不能指定其他事实的 ID")
		}
		if exists {
			o.FactID = previous.FactID
			o.FactRevision = previous.FactRevision
		} else {
			o.FactID = newEventID()
			o.FactRevision = 0
		}
		if exists && previous.Kind != o.Kind {
			return CompositionResult{}, nil, compositionError("已发布结果类型不可替换；请撤销原结果并添加新结果")
		}
		if exists && previous.Goal != nil && previous.Goal.CalibrationFactID != "" && (o.Goal == nil || previous.Goal.CalibrationFactID != o.Goal.CalibrationFactID || previous.TeamID != o.TeamID) {
			return CompositionResult{}, nil, compositionError("已有校准归属不能迁移；请更正原球或撤销后重新对账")
		}
		if cmd.Mode == "revoke" {
			o.Ruling = "invalid"
		}
		if exists && reflect.DeepEqual(*o, previous) && c.Status == old.Status && c.Clock == old.Clock && c.Period == old.Period {
			continue
		}
		if o.Kind == "score_calibration" && o.Calibration != nil {
			if exists && !reflect.DeepEqual(previous.Calibration, o.Calibration) {
				return CompositionResult{}, nil, compositionError("请新增比分校准，保留原校准水位")
			}
			if o.Ruling != "valid" {
				for _, ev := range next {
					if ev.Status == "active" && ev.FormalOutcome != nil && ev.FormalOutcome.Goal != nil && ev.FormalOutcome.Goal.CalibrationFactID == o.FactID {
						return CompositionResult{}, nil, compositionError("此校准已有进球归属，不能单独撤销")
					}
				}
			}
			projection, e := (FactLedgerEngine{}).Project(FactLedgerProjectInput{MatchID: matchID, Events: next, Config: config, Clock: clock, Now: now})
			if e != nil {
				return CompositionResult{}, nil, e
			}
			if !exists && o.Calibration.Before != projection.Snapshot.Score {
				return CompositionResult{}, nil, fmt.Errorf("%w: 校准前比分已经变化", ErrConflict)
			}
		}
		if o.Kind == "goal" && o.Goal != nil && o.Goal.CalibrationFactID != "" {
			if err := validateCalibrationAllocation(next, *o); err != nil {
				return CompositionResult{}, nil, err
			}
		}
		o.FactRevision++
		nextSeq++
		ev := MatchEvent{ID: newEventID(), MatchID: matchID, FactID: o.FactID, FactRevision: o.FactRevision, RecordedSequence: nextSeq, Source: "operator", OperatorID: cmd.OperatorID, Period: c.Period, Clock: c.Clock, EventType: o.Kind, TeamID: o.TeamID, Description: strings.TrimSpace(o.Description), Intensity: c.Response.Intensity, Status: "active", Visibility: "public", Confirmed: true, FactStatus: FactStatusConfirmed, ConfirmedBy: cmd.OperatorID, CreatedAt: c.UpdatedAt, UpdatedAt: c.UpdatedAt, PublicAt: c.UpdatedAt, FormalOutcome: cloneJSON(o)}
		ev.TeamName = config.HomeTeam
		ev.Tags = []string{}
		if o.TeamID == "away" {
			ev.TeamName = config.AwayTeam
		}
		ev.Participants = outcomeParticipants(*o)
		ev.EventType = outcomeEventType(*o)
		if o.Kind == "goal" && o.Goal != nil && o.Ruling != "valid" {
			ev.EventType = "goal_cancelled"
			if o.Ruling == "pending" {
				ev.EventType = "var_check"
			}
		}
		if ev.Description == "" {
			ev.Description = c.Description
		}
		if ev.Description == "" {
			ev.Description = c.Title
		}
		if ev.Description == "" {
			ev.Description = "比赛事件"
		}
		if cmd.Mode == "candidate" {
			ev.Confirmed = false
			ev.FactStatus = FactStatusProvisional
			ev.PublicAt = ""
		}
		if exists {
			for j := range next {
				if next[j].FactID == o.FactID && next[j].Status == "active" {
					ev.RevisionOf = next[j].ID
					next[j].Status = "corrected"
				}
			}
		}
		if o.Substitution != nil && o.Ruling == "valid" {
			if err := validateSubstitutionLineup(ev, config, next); err != nil {
				return CompositionResult{}, nil, err
			}
		}
		if o.Kind == "goal" && o.Ruling == "valid" && (!exists || previous.Ruling != "valid") {
			major = true
		}
		if o.Ruling == "valid" && (!exists || previous.Ruling != "valid") && ((o.Kind == "discipline" && includes([]string{"red_card", "second_yellow"}, o.Detail)) || (o.Kind == "restart" && o.Detail == "penalty")) {
			major = true
		}
		if exists && previous.Ruling != o.Ruling {
			major = true
		}
		next = append(next, ev)
		changedIDs = append(changedIDs, o.FactID)
	}
	c = withOutcomeReferences(c, newOut)
	if err := validateShootoutAttempts(next); err != nil {
		return CompositionResult{}, nil, err
	}
	if err := validateTacticalReferences(next); err != nil {
		return CompositionResult{}, nil, err
	}
	p, err := (FactLedgerEngine{}).Project(FactLedgerProjectInput{MatchID: matchID, Events: next, Config: config, Clock: clock, Now: now})
	if err != nil {
		return CompositionResult{}, nil, err
	}
	kind := "initial"
	mode := c.Response.Mode
	if old.Revision > 0 && old.Status != "candidate" {
		kind = "supplement"
		if major || cmd.Mode == "revoke" {
			kind = "correction"
		} else if !c.Response.Override {
			mode = "facts_only"
		}
	}
	if cmd.Mode == "candidate" {
		mode = "facts_only"
	}
	nextSeq++
	publication := &CompositionPublication{ID: matchID + ":" + cmd.CommandID, CompositionID: c.ID, CompositionRevision: c.Revision, MatchID: matchID, ResponseMode: mode, Kind: kind, Composition: c, FactIDs: changedIDs, Snapshot: p.Snapshot}
	return CompositionResult{Composition: c, Snapshot: p.Snapshot, MatchFactVersion: nextSeq, Warnings: warnings, Publication: publication}, next, nil
}
func validateCalibrationAllocation(events []MatchEvent, o FormalOutcome) error {
	var calibration *FormalOutcome
	used := 0
	for _, e := range events {
		if e.Status != "active" || e.FormalOutcome == nil {
			continue
		}
		x := e.FormalOutcome
		if e.FactID == o.Goal.CalibrationFactID && IsPublicFact(e) {
			calibration = x
		}
		if x.Goal != nil && x.Goal.CalibrationFactID == o.Goal.CalibrationFactID && e.FactID != o.FactID && x.TeamID == o.TeamID {
			used++
		}
	}
	if calibration == nil || calibration.Calibration == nil {
		return compositionError("请选择有效的比分校准归属")
	}
	b, a := calibration.Calibration.Before, calibration.Calibration.After
	capacity := a.Home - b.Home
	if o.TeamID == "away" {
		capacity = a.Away - b.Away
	}
	if used >= capacity {
		return compositionError("该球队在此校准中没有剩余待对账进球")
	}
	return nil
}
func validateShootoutAttempts(events []MatchEvent) error {
	seen := map[string]bool{}
	attempts := map[string]*ShootoutKick{}
	publicAttempts := map[string]bool{}
	opportunities := map[string]*ShootoutKick{}
	teamKicks := map[string]string{}
	opportunityAttempts := map[string]bool{}
	for _, e := range events {
		if e.Status != "active" || e.FormalOutcome == nil || e.FormalOutcome.ShootoutKick == nil {
			continue
		}
		k := e.FormalOutcome.ShootoutKick
		if attempts[k.ID] != nil {
			return compositionError("点球尝试 ID 已被其他正式结果使用")
		}
		attempts[k.ID] = k
		publicAttempts[k.ID] = IsPublicFact(e)
		if previous := opportunities[k.OpportunityID]; previous != nil && (previous.TeamID != k.TeamID || previous.KickNumber != k.KickNumber) {
			return compositionError("同一主罚机会必须属于同一球队和轮次")
		}
		opportunities[k.OpportunityID] = k
		kickKey := fmt.Sprintf("%s:%d", k.TeamID, k.KickNumber)
		if opportunityID, exists := teamKicks[kickKey]; exists && opportunityID != k.OpportunityID {
			return compositionError("同一球队同一轮次只能有一个主罚机会，重罚须沿用原机会")
		}
		teamKicks[kickKey] = k.OpportunityID
		attemptKey := fmt.Sprintf("%s:%d", k.OpportunityID, k.AttemptNumber)
		if opportunityAttempts[attemptKey] {
			return compositionError("同一主罚机会的尝试序号不能重复")
		}
		opportunityAttempts[attemptKey] = true
	}
	for _, e := range events {
		if !IsPublicFact(e) || e.FormalOutcome == nil || e.FormalOutcome.ShootoutKick == nil {
			continue
		}
		k := e.FormalOutcome.ShootoutKick
		if k.AttemptNumber > 1 {
			previous := attempts[k.PreviousAttemptID]
			if previous == nil || !publicAttempts[k.PreviousAttemptID] || previous.OpportunityID != k.OpportunityID || previous.TeamID != k.TeamID || previous.KickNumber != k.KickNumber || previous.AttemptNumber+1 != k.AttemptNumber || previous.Ruling != "invalid" {
				return compositionError("重罚须关联同一主罚机会的已作废前一次尝试")
			}
		}
		if k.Ruling != "valid" {
			continue
		}
		key := k.TeamID + ":" + k.OpportunityID
		if seen[key] {
			return compositionError("同一主罚机会只能有一次有效尝试，请先作废原尝试")
		}
		seen[key] = true
	}
	return nil
}
func outcomeParticipants(o FormalOutcome) []Participant {
	out := []Participant{}
	add := func(role string, a Actor) {
		if a.State == "known" && a.Name != "" {
			out = append(out, Participant{Role: role, Name: a.Name, TeamID: a.TeamID})
		}
	}
	for _, p := range o.Participants {
		add(p.Role, p.Actor)
	}
	if o.Goal != nil {
		add("scorer", o.Goal.Scorer)
		if o.Goal.Assist.State == "known" && o.Goal.Assist.Player != nil {
			add("assist", *o.Goal.Assist.Player)
		}
	}
	if o.Substitution != nil {
		add("sub_off", o.Substitution.Off)
		add("sub_on", o.Substitution.On)
	}
	if o.ShootoutKick != nil {
		add("kicker", o.ShootoutKick.Kicker)
		add("goalkeeper", o.ShootoutKick.Goalkeeper)
	}
	return out
}
func outcomeEventType(o FormalOutcome) string {
	if o.Ruling == "invalid" && o.Kind == "goal" {
		return "goal_cancelled"
	}
	if o.Ruling == "pending" {
		if o.Kind == "goal" {
			return "var_check"
		}
		return "operator_note"
	}
	switch o.Kind {
	case "discipline":
		if o.Detail == "second_yellow" {
			return "red_card"
		}
		return o.Detail
	case "restart":
		if o.Detail == "penalty" {
			return "penalty"
		}
		return "operator_note"
	case "phase":
		switch o.Detail {
		case "first_half":
			return "match_start"
		case "halftime":
			return "halftime"
		case "fulltime":
			return "match_end"
		}
		return "phase"
	case "score_calibration":
		return "score_correction"
	case "review":
		return "var_result"
	case "other":
		return "operator_note"
	default:
		return o.Kind
	}
}
func publicationEvent(result CompositionResult) MatchEvent {
	p, c := result.Publication, result.Composition
	kind := "attack"
	for _, o := range allCompositionOutcomes(c) {
		if o.Ruling == "valid" || o.Kind == "goal" {
			kind = outcomeEventType(o)
			if o.Kind == "goal" {
				break
			}
		}
	}
	tags := []string{}
	if p.ResponseMode == "facts_only" {
		tags = append(tags, "proactive=quiet")
	} else if p.ResponseMode == "manual" {
		tags = append(tags, "proactive=manual")
	}
	participants := []Participant{}
	for _, a := range c.Actions {
		for _, actor := range a.Actors {
			if actor.State == "known" && actor.Name != "" {
				participants = append(participants, Participant{Role: "process", Name: actor.Name, TeamID: actor.TeamID})
			}
		}
	}
	for _, o := range allCompositionOutcomes(c) {
		participants = append(participants, outcomeParticipants(o)...)
	}
	ev := MatchEvent{ID: p.ID, MatchID: c.MatchID, FactID: p.ID, FactRevision: c.Revision, FactStatus: FactStatusConfirmed, Status: "active", Visibility: "public", Confirmed: true, EventType: kind, Period: c.Period, Clock: c.Clock, Score: result.Snapshot.Score, Description: compositionDescription(c), Participants: participants, ProactiveText: c.Response.ManualText, RecommendedAction: c.Response.RecommendedAction, Intensity: c.Response.Intensity, Tags: tags, Publication: p, CreatedAt: c.UpdatedAt, UpdatedAt: c.UpdatedAt}
	for _, o := range allCompositionOutcomes(c) {
		if o.Kind == "goal" && o.Goal != nil {
			ev.TeamID = o.TeamID
			ev.TeamName = result.Snapshot.HomeTeam
			if o.TeamID == "away" {
				ev.TeamName = result.Snapshot.AwayTeam
			}
			if o.Goal.Scorer.State == "known" {
				ev.PlayerName = o.Goal.Scorer.Name
			}
			break
		}
	}
	return ev
}

var actionLabels = map[string]string{"receive": "接球", "pass": "传球", "carry": "带球", "dribble": "突破", "shoot": "射门", "run": "跑位", "screen": "掩护", "feint": "佯动", "dummy": "漏球", "press": "施压", "mark": "盯防", "double_team": "夹抢", "recover": "回追", "tackle": "抢断", "intercept": "拦截", "block": "封堵", "clear": "解围", "save": "扑救", "come_out": "出击", "claim": "摘球", "punch": "击球", "distribute": "出球", "duel": "身体对抗", "aerial_duel": "争顶", "slide_tackle": "铲抢", "hold": "拉拽", "push": "推搡", "hand_contact": "手臂触球", "other": "其他动作"}

func compositionDescription(c Composition) string {
	lines := []string{}
	if c.Description != "" {
		lines = append(lines, c.Description)
	} else if c.Title != "" {
		lines = append(lines, c.Title)
	}
	actorName := func(a Actor) string {
		if a.State == "known" {
			if a.Name != "" {
				return a.Name
			}
			return "整队"
		}
		return "人员待核实"
	}
	for _, a := range c.Actions {
		names := []string{}
		for _, p := range a.Actors {
			names = append(names, actorName(p))
		}
		result := map[string]string{"pending": "结果待核实", "completed": "完成", "blocked": "被封堵", "saved": "被扑出", "in_net": "入网", "missed": "偏出"}[a.Result.Main]
		if result == "" {
			result = a.Result.Main
		}
		lines = append(lines, strings.Join(names, "、")+actionLabels[a.Kind]+"（"+result+"）")
	}
	for _, o := range allCompositionOutcomes(c) {
		ruling := map[string]string{"valid": "有效", "invalid": "无效／已取消", "pending": "待判定"}[o.Ruling]
		if o.Kind == "goal" && o.Goal != nil {
			assist := "助攻待核实"
			if o.Goal.Assist.State == "none" {
				assist = "确认没有助攻"
			}
			if o.Goal.Assist.State == "known" && o.Goal.Assist.Player != nil {
				assist = "助攻：" + actorName(*o.Goal.Assist.Player)
			}
			lines = append(lines, "进球"+ruling+"；射手："+actorName(o.Goal.Scorer)+"；"+assist)
		} else if o.Substitution != nil {
			p := o.Substitution
			lines = append(lines, actorName(p.Off)+"下场、"+actorName(p.On)+"上场（"+ruling+"）")
		} else if o.TacticalState != nil {
			p := o.TacticalState
			lines = append(lines, p.Content+"（"+p.StartClock+"–"+p.EndClock+"）")
		} else if o.ShootoutKick != nil {
			p := o.ShootoutKick
			label := map[string]string{"scored": "罚进", "missed": "罚失", "saved": "被扑出", "pending": "结果待核实"}[p.Result]
			lines = append(lines, "点球主罚："+actorName(p.Kicker)+"，门将："+actorName(p.Goalkeeper)+"，"+label+"（"+ruling+"）")
		} else if o.Description != "" {
			lines = append(lines, o.Description+"（"+ruling+"）")
		}
	}
	return strings.TrimSpace(strings.Join(lines, "；"))
}
func (s *Store) composerLocked(matchID string) *compositionState {
	if s.compositions == nil {
		s.compositions = map[string]*compositionState{}
	}
	if s.compositions[matchID] == nil {
		s.compositions[matchID] = newCompositionState()
	}
	return s.compositions[matchID]
}
func (s *Store) PreviewComposition(_ context.Context, matchID string, cmd CompositionCommand) (CompositionResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.composerLocked(matchID)
	if saved, ok := state.Commands[cmd.CommandID]; ok {
		if saved.Hash != commandHash(cmd) {
			return CompositionResult{}, ErrConflict
		}
		r := cloneJSON(saved.Result)
		r.Replayed = true
		return r, nil
	}
	var old Composition
	if h := state.Records[cmd.Composition.ID]; len(h) > 0 {
		old = currentComposition(h[len(h)-1], s.events[matchID])
	}
	r, _, err := buildComposition(matchID, cmd, old, s.events[matchID], s.configs[matchID], s.clocks[matchID], compositionVersion(s.events[matchID], state), s.now())
	return r, err
}
func (s *Store) PublishComposition(_ context.Context, matchID string, cmd CompositionCommand) (CompositionResult, error) {
	s.mu.Lock()
	state := s.composerLocked(matchID)
	hash := commandHash(cmd)
	if saved, ok := state.Commands[cmd.CommandID]; ok {
		s.mu.Unlock()
		if saved.Hash != hash {
			return CompositionResult{}, ErrConflict
		}
		r := cloneJSON(saved.Result)
		r.Replayed = true
		return r, nil
	}
	var old Composition
	if h := state.Records[cmd.Composition.ID]; len(h) > 0 {
		old = currentComposition(h[len(h)-1], s.events[matchID])
	}
	r, next, err := buildComposition(matchID, cmd, old, s.events[matchID], s.configs[matchID], s.clocks[matchID], compositionVersion(s.events[matchID], state), s.now())
	if err != nil {
		s.mu.Unlock()
		return CompositionResult{}, err
	}
	known := map[string]bool{}
	for _, ev := range s.events[matchID] {
		known[ev.ID] = true
	}
	s.events[matchID] = next
	for _, ev := range next {
		if !known[ev.ID] && ev.Status == "active" && ev.FormalOutcome != nil {
			s.recordFactRevisionLocked(matchID, ev)
		}
	}
	state.Records[r.Composition.ID] = append(state.Records[r.Composition.ID], cloneJSON(r.Composition))
	state.Version = r.MatchFactVersion
	if s.nextID < state.Version {
		s.nextID = state.Version
	}
	state.Commands[cmd.CommandID] = compositionReceipt{hash, cloneJSON(r)}
	subs := s.subscriberListLocked(matchID)
	s.mu.Unlock()
	if cmd.Mode != "candidate" {
		s.publish(subs, publicationEvent(r))
	}
	return cloneJSON(r), nil
}
func currentComposition(c Composition, events []MatchEvent) Composition {
	out := allCompositionOutcomes(c)
	for i := range out {
		for _, ev := range events {
			if ev.FactID == out[i].FactID && ev.Status == "active" && ev.FormalOutcome != nil {
				out[i] = cloneJSON(*ev.FormalOutcome)
				out[i].FactID = ev.FactID
				out[i].FactRevision = ev.FactRevision
				if ev.FactStatus == FactStatusRevoked {
					out[i].Ruling = "invalid"
				}
			}
		}
	}
	return withOutcomeReferences(cloneJSON(c), out)
}
func (s *Store) Compositions(_ context.Context, matchID string) ([]Composition, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.composerLocked(matchID)
	out := []Composition{}
	for _, h := range state.Records {
		out = append(out, currentComposition(h[len(h)-1], s.events[matchID]))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out, compositionVersion(s.events[matchID], state), nil
}
func (s *Store) Composition(ctx context.Context, matchID, id string) (Composition, error) {
	all, _, err := s.Compositions(ctx, matchID)
	for _, c := range all {
		if c.ID == id {
			return c, err
		}
	}
	return Composition{}, ErrNotFound
}
