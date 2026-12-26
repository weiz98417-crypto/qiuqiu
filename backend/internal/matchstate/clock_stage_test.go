package matchstate

import (
	"testing"
	"time"
)

func TestStageBreakAnchorAndContinue(t *testing.T) {
	s := NewStore()
	now := time.Now()
	s.now = func() time.Time { return now }
	first, err := s.SetClock("stage", ClockCommand{Action: "apply_stage", Period: "first_half", CommandID: "start", OperatorID: "director"})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(47 * time.Minute)
	rest, err := s.SetClock("stage", ClockCommand{Action: "apply_stage", Period: "halftime", ExpectedVersion: first.Version, CommandID: "rest", OperatorID: "director"})
	if err != nil || rest.Running || rest.ElapsedSeconds != 2820 {
		t.Fatalf("break %+v %v", rest, err)
	}
	second, err := s.SetClock("stage", ClockCommand{Action: "apply_stage", Period: "second_half", ExpectedVersion: rest.Version, CommandID: "second", OperatorID: "director"})
	if err != nil || !second.Running || second.ElapsedSeconds != 2700 {
		t.Fatalf("anchor %+v %v", second, err)
	}
	replay, err := s.SetClock("stage", ClockCommand{Action: "apply_stage", Period: "second_half", ExpectedVersion: rest.Version, CommandID: "second", OperatorID: "director"})
	if err != nil || replay.Version != second.Version {
		t.Fatalf("replay %+v %v", replay, err)
	}
	now = now.Add(time.Minute)
	pause, err := s.SetClock("stage", ClockCommand{Action: "pause", ExpectedVersion: second.Version})
	if err != nil {
		t.Fatal(err)
	}
	resume, err := s.SetClock("stage", ClockCommand{Action: "continue", ExpectedVersion: pause.Version})
	if err != nil || resume.ElapsedSeconds != 2760 {
		t.Fatalf("continue %+v %v", resume, err)
	}
}
