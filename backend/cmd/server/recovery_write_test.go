package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"qiuqiu/internal/operatorauth"
	"qiuqiu/internal/operatorwrite"
)

type recoveryAuditDirectory struct {
	*operatorauth.MemoryStore
	failAt int
	calls  int
}

func (directory *recoveryAuditDirectory) AppendAudit(ctx context.Context, operator, action, object string) error {
	directory.calls++
	if directory.calls == directory.failAt {
		return errors.New("private audit backend failure")
	}
	return directory.MemoryStore.AppendAudit(ctx, operator, action, object)
}

func TestRecoveryWriteRequiresAuditBeforeSideEffectsAndReplaysOnlyAuditedSuccess(t *testing.T) {
	harness := newConsoleHarness(t)
	harness.seedOperators(t)
	directory := &recoveryAuditDirectory{MemoryStore: harness.operators, failAt: 1}
	deps := consoleAPI{
		authz: newOperatorAuthz(harness.cfg, directory), operators: directory,
		writes: operatorwrite.NewMemoryService(),
	}
	sideEffects := 0
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deps.executeRecoveryWrite(w, r, "recovery:test", "recovery.source.restart", []byte("{}"), func(ctx context.Context) (operatorwrite.Response, error) {
			sideEffects++
			return operatorwrite.JSONResponse(http.StatusOK, map[string]string{"status": "started"})
		})
	})
	request := consoleRequest{
		method: http.MethodPost, path: "/api/console/recovery/matches/m1/source",
		token: consoleDirectorToken, idempotencyKey: "audited-recovery", body: "{}", handler: handler,
	}
	failed := doConsoleRequest(t, request)
	if failed.Code != http.StatusInternalServerError || sideEffects != 0 {
		t.Fatalf("unaudited recovery status=%d effects=%d", failed.Code, sideEffects)
	}
	if strings.Contains(failed.Body.String(), "private") {
		t.Fatal("audit failure exposed a raw error")
	}
	directory.failAt = 0
	success := doConsoleRequest(t, request)
	replayed := doConsoleRequest(t, request)
	if success.Code != http.StatusOK || replayed.Code != http.StatusOK || sideEffects != 1 || replayed.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("audited replay status=%d/%d effects=%d", success.Code, replayed.Code, sideEffects)
	}
	audit, err := directory.RecentAudit(context.Background(), 10)
	if err != nil || len(audit) != 2 || audit[0].Action != "recovery.source.restart.http_200.started" || audit[1].Action != "recovery.source.restart.requested" {
		t.Fatalf("audit=%+v err=%v", audit, err)
	}
}

func TestRecoveryWriteCannotReportSuccessWhenResultAuditFails(t *testing.T) {
	harness := newConsoleHarness(t)
	harness.seedOperators(t)
	directory := &recoveryAuditDirectory{MemoryStore: harness.operators, failAt: 2}
	deps := consoleAPI{authz: newOperatorAuthz(harness.cfg, directory), operators: directory, writes: operatorwrite.NewMemoryService()}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/console/recovery/matches/m1/source", strings.NewReader("{}"))
	request.Header.Set("Authorization", "Bearer "+consoleDirectorToken)
	request.Header.Set("Idempotency-Key", "failed-result-audit")
	deps.executeRecoveryWrite(recorder, request, "recovery:test", "recovery.source.restart", []byte("{}"), func(ctx context.Context) (operatorwrite.Response, error) {
		return operatorwrite.JSONResponse(http.StatusOK, map[string]string{"status": "started"})
	})
	if recorder.Code != http.StatusInternalServerError || recorder.Header().Get("Idempotency-Replayed") == "true" {
		t.Fatalf("result audit failure status=%d body=%s", recorder.Code, recorder.Body)
	}
	audit, err := directory.RecentAudit(context.Background(), 10)
	if err != nil || len(audit) != 1 || audit[0].Action != "recovery.source.restart.requested" {
		t.Fatalf("pending intent audit=%+v err=%v", audit, err)
	}
}
