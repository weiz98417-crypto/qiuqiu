package main

import (
	"net/http"
	"strconv"

	"qiuqiu/internal/interaction"
)

func (deps consoleAPI) handleOpsHistory(w http.ResponseWriter, r *http.Request) {
	reader, ok := deps.ledger.(interaction.RecentLedger)
	if !ok {
		http.Error(w, "interaction history unavailable", http.StatusServiceUnavailable)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	events, err := reader.ListRecent(r.Context(), limit)
	if err != nil {
		http.Error(w, "interaction history unavailable", http.StatusServiceUnavailable)
		return
	}
	rows := make([]OpsEventWire, 0, len(events))
	for _, event := range events {
		rows = append(rows, trimOpsEvent(event))
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": rows})
}
