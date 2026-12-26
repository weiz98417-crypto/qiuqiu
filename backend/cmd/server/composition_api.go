package main

import (
	"context"
	"net/http"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/operatorwrite"
)

func (m matchAPI) compositionStore(w http.ResponseWriter) (matchstate.CompositionRepository, bool) {
	s, ok := m.store.(matchstate.CompositionRepository)
	if !ok {
		http.Error(w, "完整事件编排暂不可用", http.StatusServiceUnavailable)
	}
	return s, ok
}
func (m matchAPI) handleCompositions(w http.ResponseWriter, r *http.Request) {
	s, ok := m.compositionStore(w)
	if !ok {
		return
	}
	all, version, err := s.Compositions(r.Context(), r.PathValue("matchId"))
	if err != nil {
		writeMatchStateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"compositions": all, "matchFactVersion": version})
}
func (m matchAPI) handleComposition(w http.ResponseWriter, r *http.Request) {
	s, ok := m.compositionStore(w)
	if !ok {
		return
	}
	c, err := s.Composition(r.Context(), r.PathValue("matchId"), r.PathValue("compositionId"))
	if err != nil {
		writeMatchStateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}
func (m matchAPI) handleCompositionHistory(w http.ResponseWriter, r *http.Request) {
	s, ok := m.compositionStore(w)
	if !ok {
		return
	}
	history, err := s.CompositionHistory(r.Context(), r.PathValue("matchId"), r.PathValue("compositionId"))
	if err != nil {
		writeMatchStateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revisions": history})
}
func (m matchAPI) compositionCommand(w http.ResponseWriter, r *http.Request, preview bool) {
	s, ok := m.compositionStore(w)
	if !ok {
		return
	}
	operator, ok := operatorClaims(m.authz, w, r)
	if !ok {
		return
	}
	var cmd matchstate.CompositionCommand
	body, err := decodeOperatorJSON(w, r, &cmd)
	if err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	cmd.OperatorID = operator.Subject
	if id := r.PathValue("compositionId"); id != "" && id != cmd.Composition.ID {
		http.Error(w, "编排 ID 与路径不一致", http.StatusBadRequest)
		return
	}
	if !preview {
		if (r.PathValue("compositionId") == "" && (cmd.ExpectedRevision != 0 || cmd.Mode == "revoke")) || (r.PathValue("compositionId") != "" && cmd.ExpectedRevision < 1) {
			http.Error(w, "新建与历史修订必须使用对应的接口", http.StatusBadRequest)
			return
		}
	}
	if preview {
		result, err := s.PreviewComposition(r.Context(), r.PathValue("matchId"), cmd)
		if err != nil {
			writeMatchStateError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
		return
	}
	// The durable command identity is also the transport identity after reopen.
	if r.Header.Get("Idempotency-Key") == "" {
		r.Header.Set("Idempotency-Key", cmd.CommandID)
	}
	executeOperatorWrite(w, r, m.operatorWrites, r.PathValue("matchId"), "compositions.publish", body, func(ctx context.Context) (operatorwrite.Response, error) {
		result, err := s.PublishComposition(ctx, r.PathValue("matchId"), cmd)
		if err != nil {
			return operatorwrite.Response{}, matchStateWriteError(err)
		}
		return operatorwrite.JSONResponse(http.StatusOK, result)
	})
}
func (m matchAPI) handleCompositionPreview(w http.ResponseWriter, r *http.Request) {
	m.compositionCommand(w, r, true)
}
func (m matchAPI) handleCompositionPublish(w http.ResponseWriter, r *http.Request) {
	m.compositionCommand(w, r, false)
}
