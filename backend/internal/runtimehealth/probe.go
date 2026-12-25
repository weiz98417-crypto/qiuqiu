package runtimehealth

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

type Check func(context.Context) error

type Probe struct {
	mu       sync.RWMutex
	draining bool
	required map[string]Check
	optional map[string]Check
	clock    func() time.Time
}

func New(required, optional map[string]Check) *Probe {
	return &Probe{
		required: cloneChecks(required),
		optional: cloneChecks(optional),
		clock:    time.Now,
	}
}

func (probe *Probe) Live(writer http.ResponseWriter, _ *http.Request) {
	writeStatus(writer, http.StatusOK, map[string]interface{}{"status": "alive"})
}

func (probe *Probe) Ready(writer http.ResponseWriter, request *http.Request) {
	probe.mu.RLock()
	draining := probe.draining
	required := cloneChecks(probe.required)
	optional := cloneChecks(probe.optional)
	probe.mu.RUnlock()
	result := map[string]string{}
	checkContext, cancel := context.WithTimeout(request.Context(), 2*time.Second)
	defer cancel()
	ready := !draining
	for name, check := range required {
		if err := check(checkContext); err != nil {
			ready = false
			result[name] = "unavailable"
			continue
		}
		result[name] = "ok"
	}
	for name, check := range optional {
		if err := check(checkContext); err != nil {
			result[name] = "degraded"
			continue
		}
		result[name] = "ok"
	}
	status := "ready"
	if draining {
		status = "draining"
	} else if !ready {
		status = "blocked"
	}
	code := http.StatusOK
	if !ready {
		code = http.StatusServiceUnavailable
	}
	writeStatus(writer, code, map[string]interface{}{"status": status, "checks": result, "checkedAt": probe.clock().UTC().Format(time.RFC3339Nano)})
}

func (probe *Probe) Drain() {
	probe.mu.Lock()
	probe.draining = true
	probe.mu.Unlock()
}

func (probe *Probe) IsDraining() bool {
	probe.mu.RLock()
	defer probe.mu.RUnlock()
	return probe.draining
}

func cloneChecks(source map[string]Check) map[string]Check {
	result := make(map[string]Check, len(source))
	for name, check := range source {
		result[name] = check
	}
	return result
}

func writeStatus(writer http.ResponseWriter, status int, payload interface{}) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(payload)
}
