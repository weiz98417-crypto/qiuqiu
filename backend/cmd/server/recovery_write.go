package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"qiuqiu/internal/auth"
	"qiuqiu/internal/operatorauth"
	"qiuqiu/internal/operatorwrite"
)

func (deps consoleAPI) requireRecoveryAudit(ctx context.Context, operator auth.Claims, action, object string) error {
	if deps.operators == nil {
		return operatorauth.ErrAuditNotStored
	}
	auditCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return deps.operators.AppendAudit(auditCtx, operatorName(operator), action, object)
}

func (deps consoleAPI) executeRecoveryWrite(w http.ResponseWriter, r *http.Request, scope, action string, body []byte, operation operatorwrite.Operation) {
	operator, authorized := operatorClaims(deps.authz, w, r)
	if !authorized {
		return
	}
	requested := false
	response, replayed, writeErr := runOperatorWrite(r, deps.writes, scope, action, body, func(ctx context.Context) (operatorwrite.Response, error) {
		if err := deps.requireRecoveryAudit(ctx, operator, action+".requested", r.URL.Path); err != nil {
			return operatorwrite.Response{}, err
		}
		requested = true
		response, operationErr := operation(ctx)
		var httpError *operatorHTTPError
		if errors.As(operationErr, &httpError) {
			response, operationErr = operatorwrite.JSONResponse(httpError.Status, map[string]string{"error": httpError.Message})
		}
		outcome := "domain_unavailable"
		if operationErr == nil {
			outcome = "http_" + strconv.Itoa(response.StatusCode)
			var fields map[string]json.RawMessage
			if json.Unmarshal(response.Body, &fields) == nil {
				for _, field := range []string{"reasonCode", "status"} {
					var code string
					if json.Unmarshal(fields[field], &code) == nil && code != "" {
						outcome += "." + code
						break
					}
				}
			}
		}
		if err := deps.requireRecoveryAudit(ctx, operator, action+"."+outcome, r.URL.Path); err != nil {
			return operatorwrite.Response{}, err
		}
		return response, operationErr
	})
	if writeErr != nil && requested && operatorWriteIsAtomic(action) {
		// The transaction rolled its audits back with the mutation. Keep the
		// failed attempt separately without claiming that any work committed.
		if err := deps.requireRecoveryAudit(context.WithoutCancel(r.Context()), operator, action+".failed_attempt", r.URL.Path); err != nil {
			writeErr = err
		}
	}
	writeOperatorResult(w, response, replayed, writeErr)
}
