package matchstate

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	ClockActionStart  = "start"
	ClockActionPause  = "pause"
	ClockActionSet    = "set"
	ClockActionAdjust = "adjust"

	maxClockElapsedSeconds = 6 * 60 * 60
)

type MatchClock struct {
	MinimumStoppageSeconds *int            `json:"minimumStoppageSeconds,omitempty"`
	LastOperation          *ClockOperation `json:"lastOperation,omitempty"`
	MatchID                string          `json:"matchId"`
	Period                 string          `json:"period"`
	ElapsedSeconds         int             `json:"elapsedSeconds"`
	Running                bool            `json:"running"`
	AnchorAt               *time.Time      `json:"anchorAt,omitempty"`
	Source                 string          `json:"source"`
	Version                int64           `json:"version"`
	UpdatedAt              time.Time       `json:"updatedAt"`
}

type ClockCommand struct {
	CommandID              string `json:"commandId,omitempty"`
	OperatorID             string `json:"operatorId,omitempty"`
	Reason                 string `json:"reason,omitempty"`
	Reference              string `json:"reference,omitempty"`
	MinimumStoppageSeconds *int   `json:"minimumStoppageSeconds,omitempty"`
	Action                 string `json:"action"`
	Period                 string `json:"period,omitempty"`
	ElapsedSeconds         *int   `json:"elapsedSeconds,omitempty"`
	DeltaSeconds           *int   `json:"deltaSeconds,omitempty"`
	ExpectedVersion        int64  `json:"expectedVersion"`
	Source                 string `json:"source,omitempty"`
}

type ClockOperation struct {
	Version                int64     `json:"version"`
	FactID                 string    `json:"factId,omitempty"`
	CommandID              string    `json:"commandId"`
	OperatorID             string    `json:"operatorId"`
	Action                 string    `json:"action"`
	BeforePeriod           string    `json:"beforePeriod"`
	BeforeSeconds          int       `json:"beforeSeconds"`
	AfterPeriod            string    `json:"afterPeriod"`
	AfterSeconds           int       `json:"afterSeconds"`
	BeforeRunning          bool      `json:"beforeRunning"`
	AfterRunning           bool      `json:"afterRunning"`
	MinimumStoppageSeconds *int      `json:"minimumStoppageSeconds,omitempty"`
	Source                 string    `json:"source"`
	Reference              string    `json:"reference,omitempty"`
	Reason                 string    `json:"reason"`
	At                     time.Time `json:"at"`
}

type ClockRepository interface {
	Clock(matchID string) MatchClock
	SetClock(matchID string, command ClockCommand) (MatchClock, error)
	SubscribeClock(matchID string) (<-chan MatchClock, func())
}

func defaultMatchClock(matchID string) MatchClock {
	return MatchClock{
		MatchID: strings.TrimSpace(matchID),
		Period:  "pre_match",
		Source:  "system",
	}
}

func normalizeMatchClock(matchID string, clock MatchClock) MatchClock {
	if strings.TrimSpace(clock.MatchID) == "" {
		clock.MatchID = strings.TrimSpace(matchID)
	}
	if strings.TrimSpace(clock.Period) == "" {
		clock.Period = "pre_match"
	}
	clock.Period = normalizePeriod(clock.Period)
	if strings.TrimSpace(clock.Source) == "" {
		clock.Source = "system"
	}
	if clock.ElapsedSeconds < 0 {
		clock.ElapsedSeconds = 0
	} else if clock.ElapsedSeconds > maxClockElapsedSeconds {
		clock.ElapsedSeconds = maxClockElapsedSeconds
	}
	return clock
}

func applyClockCommand(current MatchClock, command ClockCommand, now time.Time) (MatchClock, error) {
	current = normalizeMatchClock(current.MatchID, current)
	if command.ExpectedVersion != current.Version {
		return MatchClock{}, fmt.Errorf("%w: expected version %d, current version %d", ErrClockVersionConflict, command.ExpectedVersion, current.Version)
	}
	now = now.UTC()
	next := current
	next.ElapsedSeconds = current.elapsedAt(now)
	if command.Period != "" {
		next.Period = normalizePeriod(command.Period)
		if !validClockPeriod(next.Period) {
			return MatchClock{}, fmt.Errorf("%w: unsupported match period %q", ErrInvalid, command.Period)
		}
	}
	if command.ElapsedSeconds != nil {
		if *command.ElapsedSeconds < 0 || *command.ElapsedSeconds > maxClockElapsedSeconds {
			return MatchClock{}, fmt.Errorf("%w: elapsedSeconds must be between 0 and 21600", ErrInvalid)
		}
		next.ElapsedSeconds = *command.ElapsedSeconds
	}

	switch strings.ToLower(strings.TrimSpace(command.Action)) {
	case ClockActionStart, "continue":
		if current.Running && current.Period != "pre_match" && command.Period == "" && command.ElapsedSeconds == nil {
			return current, nil
		}
		if current.Period == "pre_match" && command.Period == "" {
			next.Period = "first_half"
		}
		next.Running = true
		next.AnchorAt = timePointer(now)
	case "apply_stage":
		if command.Period == "" {
			return MatchClock{}, fmt.Errorf("%w: stage is required", ErrInvalid)
		}
		if next.Period == current.Period && command.ElapsedSeconds == nil {
			return current, nil
		}
		next.MinimumStoppageSeconds = nil
		switch next.Period {
		case "first_half":
			next.ElapsedSeconds = 0
			next.Running = true
		case "second_half":
			next.ElapsedSeconds = 45 * 60
			next.Running = true
		case "extra_time", "extra_time_first_half":
			next.ElapsedSeconds = 90 * 60
			next.Running = true
		case "extra_time_second_half":
			next.ElapsedSeconds = 105 * 60
			next.Running = true
		case "pre_match":
			next.ElapsedSeconds = 0
			next.Running = false
		default:
			next.Running = false
		}
		if command.ElapsedSeconds != nil {
			next.ElapsedSeconds = *command.ElapsedSeconds
		}
		if next.Running {
			next.AnchorAt = timePointer(now)
		} else {
			next.AnchorAt = nil
		}
	case "announce_stoppage":
		if command.MinimumStoppageSeconds == nil || *command.MinimumStoppageSeconds < 0 || *command.MinimumStoppageSeconds > 3600 {
			return MatchClock{}, fmt.Errorf("%w: stoppage time must be 0–3600 seconds", ErrInvalid)
		}
		minimum := *command.MinimumStoppageSeconds
		next.MinimumStoppageSeconds = &minimum
		if next.Running {
			next.AnchorAt = timePointer(now)
		}
	case ClockActionPause:
		if !current.Running && command.Period == "" && command.ElapsedSeconds == nil {
			return current, nil
		}
		next.Running = false
		next.AnchorAt = nil
	case ClockActionSet:
		if command.Period == "" && command.ElapsedSeconds == nil {
			return MatchClock{}, fmt.Errorf("%w: set clock requires period or elapsedSeconds", ErrInvalid)
		}
		if next.Running {
			next.AnchorAt = timePointer(now)
		} else {
			next.AnchorAt = nil
		}
	case ClockActionAdjust:
		if command.DeltaSeconds == nil {
			return MatchClock{}, fmt.Errorf("%w: adjust clock requires deltaSeconds", ErrInvalid)
		}
		next.ElapsedSeconds += *command.DeltaSeconds
		if next.ElapsedSeconds < 0 || next.ElapsedSeconds > maxClockElapsedSeconds {
			return MatchClock{}, fmt.Errorf("%w: adjusted clock must be between 0 and 21600", ErrInvalid)
		}
		if next.Running {
			next.AnchorAt = timePointer(now)
		} else {
			next.AnchorAt = nil
		}
	default:
		return MatchClock{}, fmt.Errorf("%w: unsupported clock action %q", ErrInvalid, command.Action)
	}

	next.Source = defaultString(strings.TrimSpace(command.Source), "operator")
	if next.Running && !runningClockPeriod(next.Period) {
		return MatchClock{}, fmt.Errorf("%w: 休息、赛前、赛后和点球大战不能启动比赛钟", ErrInvalid)
	}
	next.Version = current.Version + 1
	next.LastOperation = &ClockOperation{Version: next.Version, CommandID: command.CommandID, OperatorID: command.OperatorID, Action: command.Action, BeforePeriod: current.Period, BeforeSeconds: current.elapsedAt(now), AfterPeriod: next.Period, AfterSeconds: next.ElapsedSeconds, BeforeRunning: current.Running, AfterRunning: next.Running, MinimumStoppageSeconds: next.MinimumStoppageSeconds, Source: next.Source, Reference: command.Reference, Reason: command.Reason, At: now}
	next.UpdatedAt = now
	return next, nil
}

func (clock MatchClock) elapsedAt(now time.Time) int {
	elapsed := clock.ElapsedSeconds
	if clock.Running && clock.AnchorAt != nil {
		delta := int(now.UTC().Sub(clock.AnchorAt.UTC()).Seconds())
		if delta > 0 {
			elapsed += delta
		}
	}
	if elapsed < 0 {
		return 0
	}
	if elapsed > maxClockElapsedSeconds {
		return maxClockElapsedSeconds
	}
	return elapsed
}

func (clock MatchClock) CurrentElapsed(now time.Time) int {
	return clock.elapsedAt(now)
}

func (clock MatchClock) ActualStoppage(now time.Time) int {
	end := clockPeriodEnd(clock.Period)
	if end == 0 || clock.elapsedAt(now) <= end {
		return 0
	}
	return clock.elapsedAt(now) - end
}

// StoppageDisplay distinguishes the phase's actual overrun from the referee's
// announced minimum. Reaching either boundary never stops the running clock.
func (clock MatchClock) StoppageDisplay(now time.Time) string {
	if extra := clock.ActualStoppage(now); extra > 0 {
		return fmt.Sprintf("%d+%02d:%02d", clockPeriodEnd(clock.Period)/60, extra/60, extra%60)
	}
	return clock.displayAt(now)
}

func clockPeriodEnd(period string) int {
	switch period {
	case "first_half":
		return 45 * 60
	case "second_half":
		return 90 * 60
	case "extra_time", "extra_time_first_half":
		return 105 * 60
	case "extra_time_second_half":
		return 120 * 60
	default:
		return 0
	}
}

func (clock MatchClock) displayAt(now time.Time) string {
	elapsed := clock.elapsedAt(now)
	return fmt.Sprintf("%02d:%02d", elapsed/60, elapsed%60)
}

func validClockPeriod(period string) bool {
	switch period {
	case "pre_match", "first_half", "halftime", "second_half", "extra_time", "fulltime", "pre_extra_time", "extra_time_first_half", "extra_time_halftime", "extra_time_second_half", "pre_shootout", "shootout":
		return true
	default:
		return false
	}
}

func runningClockPeriod(period string) bool {
	return includes([]string{"first_half", "second_half", "extra_time", "extra_time_first_half", "extra_time_second_half"}, period)
}

func timePointer(value time.Time) *time.Time {
	value = value.UTC()
	return &value
}

type clockReceipt struct {
	Hash  string
	Clock MatchClock
}

func clockCommandHash(c ClockCommand) string {
	b, _ := json.Marshal(c)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
