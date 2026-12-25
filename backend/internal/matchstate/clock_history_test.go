package matchstate

import (
	"context"
	"testing"
	"time"
)

func TestStageApplicationRecordsOneSharedFactAndRetainsClockHistory(t *testing.T) {
	s := NewStore()
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	command := ClockCommand{Action: "apply_stage", Period: "first_half", CommandID: "kickoff", OperatorID: "director", Reason: "裁判鸣哨"}
	clock, err := s.SetClock("clock-history", command)
	if err != nil {
		t.Fatal(err)
	}
	events := s.PublicEvents("clock-history")
	if len(events) != 1 || events[0].EventType != "phase" || events[0].Period != "first_half" || events[0].OperatorID != "director" {
		t.Fatalf("shared phase facts = %+v", events)
	}
	if clock.LastOperation == nil || clock.LastOperation.FactID != events[0].FactID {
		t.Fatalf("missing atomic phase reference: %+v", clock)
	}
	if _, err = s.SetClock("clock-history", command); err != nil {
		t.Fatal(err)
	}
	if len(s.PublicEvents("clock-history")) != 1 {
		t.Fatal("retry duplicated phase fact")
	}
	now = now.Add(47 * time.Minute)
	clock, err = s.SetClock("clock-history", ClockCommand{Action: "pause", ExpectedVersion: clock.Version, OperatorID: "director", CommandID: "pause"})
	if err != nil {
		t.Fatal(err)
	}
	history, err := s.ClockHistory(context.Background(), "clock-history")
	if err != nil || len(history) != 2 || history[0].Action != "pause" || history[0].BeforeSeconds != 47*60 || history[0].AfterSeconds != 47*60 || history[1].Reason != "裁判鸣哨" {
		t.Fatalf("clock history = %+v, %v", history, err)
	}
	if len(s.PublicEvents("clock-history")) != 1 {
		t.Fatal("operator pause invented a formal interruption")
	}
	history[0].Reason = "mutated outside store"
	other, _ := s.ClockHistory(context.Background(), "clock-history")
	if other[0].Reason == history[0].Reason {
		t.Fatal("history aliases internal data")
	}
}

func TestClockStoppageRunsPastMinimumAndKeepsEventTimes(t *testing.T) {
	s := NewStore()
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	clock, err := s.SetClock("stoppage", ClockCommand{Action: "apply_stage", Period: "first_half"})
	if err != nil {
		t.Fatal(err)
	}
	clock, err = s.SetClock("stoppage", ClockCommand{Action: "announce_stoppage", MinimumStoppageSeconds: intPointer(120), ExpectedVersion: clock.Version})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(48*time.Minute + 10*time.Second)
	current := s.Clock("stoppage")
	if !current.Running || current.Period != "first_half" || current.ActualStoppage(now) != 190 || current.StoppageDisplay(now) != "45+03:10" {
		t.Fatalf("stoppage %+v %s", current, current.StoppageDisplay(now))
	}
	clock, err = s.SetClock("stoppage", ClockCommand{Action: "set", ElapsedSeconds: intPointer(48 * 60), Reason: "转播钟校准", OperatorID: "d", ExpectedVersion: clock.Version})
	if err != nil || !clock.Running || clock.LastOperation.BeforeSeconds != 48*60+10 || clock.LastOperation.AfterSeconds != 48*60 {
		t.Fatalf("calibration %+v %v", clock, err)
	}
	if len(s.PublicEvents("stoppage")) != 1 {
		t.Fatal("stoppage or calibration invented match facts")
	}
	clock, err = s.SetClock("stoppage", ClockCommand{Action: "apply_stage", Period: "halftime", ExpectedVersion: clock.Version})
	if err != nil {
		t.Fatal(err)
	}
	clock, err = s.SetClock("stoppage", ClockCommand{Action: "apply_stage", Period: "second_half", ExpectedVersion: clock.Version})
	if err != nil || clock.ElapsedSeconds != 45*60 || clock.MinimumStoppageSeconds != nil {
		t.Fatalf("second half %+v %v", clock, err)
	}
}

func TestClockExtraTimeAnchorsAndShootoutFreeze(t *testing.T) {
	s := NewStore()
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	clock, err := s.SetClock("extra", ClockCommand{Action: "apply_stage", Period: "extra_time_first_half"})
	if err != nil || clock.ElapsedSeconds != 5400 || !clock.Running {
		t.Fatalf("extra first %+v %v", clock, err)
	}
	now = now.Add(17 * time.Minute)
	clock, err = s.SetClock("extra", ClockCommand{Action: "apply_stage", Period: "extra_time_halftime", ExpectedVersion: clock.Version})
	if err != nil || clock.ElapsedSeconds != 6420 || clock.Running {
		t.Fatalf("extra break %+v %v", clock, err)
	}
	clock, err = s.SetClock("extra", ClockCommand{Action: "apply_stage", Period: "extra_time_second_half", ExpectedVersion: clock.Version})
	if err != nil || clock.ElapsedSeconds != 6300 || !clock.Running {
		t.Fatalf("extra second %+v %v", clock, err)
	}
	now = now.Add(16 * time.Minute)
	clock, err = s.SetClock("extra", ClockCommand{Action: "apply_stage", Period: "pre_shootout", ExpectedVersion: clock.Version})
	if err != nil || clock.ElapsedSeconds != 7260 || clock.Running {
		t.Fatalf("pre shootout %+v %v", clock, err)
	}
	now = now.Add(5 * time.Minute)
	clock, err = s.SetClock("extra", ClockCommand{Action: "apply_stage", Period: "shootout", ExpectedVersion: clock.Version})
	if err != nil || clock.ElapsedSeconds != 7260 || clock.Running {
		t.Fatalf("shootout %+v %v", clock, err)
	}
	if _, err = s.SetClock("extra", ClockCommand{Action: "continue", ExpectedVersion: clock.Version}); err == nil {
		t.Fatal("shootout restarted match minutes")
	}
}
