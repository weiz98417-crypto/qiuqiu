package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"qiuqiu/internal/memory"
)

type consolePersistedBacklog struct {
	memory.BacklogStore
	status memory.BacklogRecoveryStatus
	err    error
}

func (s *consolePersistedBacklog) BacklogRecoveryStatus(context.Context) (memory.BacklogRecoveryStatus, error) {
	return s.status, s.err
}

func TestConsoleMemoryStatusSurvivesQueueRestart(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stored memory.BacklogRecoveryStatus
		depth  int
	}{
		{"pending and parked", memory.BacklogRecoveryStatus{Pending: 2, Due: 1, Parked: 1}, 3},
		{"parked only", memory.BacklogRecoveryStatus{Parked: 1}, 1},
		{"drained", memory.BacklogRecoveryStatus{}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newConsoleHarness(t)
			// A new queue has no process-local history, while the store retains jobs.
			q := memory.NewQueue(memory.NewMemobase(memory.MemobaseConfig{BaseURL: "http://localhost", Token: "fixture"}), nil,
				&consolePersistedBacklog{status: tc.stored}, memory.WithThreads(h.fakeThreads))
			if _, depth, _ := q.Health(); depth != 0 {
				t.Fatalf("new queue depth = %d", depth)
			}
			deps := consoleAPI{matches: h.store, sessions: h.sessions, traces: h.traces, memories: q}
			overview := httptest.NewRecorder()
			deps.handleOverview(overview, httptest.NewRequest(http.MethodGet, "/api/console/overview", nil))
			if overview.Code != http.StatusOK {
				t.Fatalf("overview status = %d: %s", overview.Code, overview.Body.String())
			}
			var result struct{ Memory consoleMemoryHealth }
			decodeConsoleJSON(t, overview, &result)
			if result.Memory.BacklogDepth != tc.depth || result.Memory.Degraded != (tc.depth > 0) {
				t.Fatalf("overview memory = %+v, want depth %d", result.Memory, tc.depth)
			}
			recovery := httptest.NewRecorder()
			deps.handleRecoverySnapshot(recovery, httptest.NewRequest(http.MethodGet, "/api/console/recovery", nil))
			if recovery.Code != http.StatusOK {
				t.Fatalf("recovery status = %d: %s", recovery.Code, recovery.Body.String())
			}
			var snapshot struct {
				Domains map[string]struct {
					BacklogDepth int
					Pending      int
					Due          int
					Parked       int
					Degraded     bool
				}
			}
			decodeConsoleJSON(t, recovery, &snapshot)
			status := snapshot.Domains["memory_backlog"]
			if status.BacklogDepth != tc.depth || status.Pending != tc.stored.Pending || status.Due != tc.stored.Due || status.Parked != tc.stored.Parked || status.Degraded != result.Memory.Degraded {
				t.Fatalf("recovery memory = %+v; overview = %+v", status, result.Memory)
			}
		})
	}
}

func TestConsoleOverviewDoesNotReportHealthyWhenBacklogReadFails(t *testing.T) {
	h := newConsoleHarness(t)
	q := memory.NewQueue(memory.NewMemobase(memory.MemobaseConfig{}), nil, &consolePersistedBacklog{err: errors.New("database unavailable")})
	deps := consoleAPI{matches: h.store, sessions: h.sessions, memories: q}
	r := httptest.NewRecorder()
	deps.handleOverview(r, httptest.NewRequest(http.MethodGet, "/api/console/overview", nil))
	if r.Code != http.StatusServiceUnavailable {
		t.Fatalf("overview status = %d, want 503", r.Code)
	}
}
