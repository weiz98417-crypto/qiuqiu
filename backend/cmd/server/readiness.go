package main

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"time"

	"qiuqiu/internal/asr"
	"qiuqiu/internal/config"
	"qiuqiu/internal/llm"
	"qiuqiu/internal/resilience"
)

type readinessComponent struct {
	Status  string `json:"status"`
	Detail  string `json:"detail,omitempty"`
	Circuit string `json:"circuit,omitempty"`
}

type readinessResponse struct {
	Status     string                          `json:"status"`
	Components map[string]readinessComponent  `json:"components"`
}

type readinessPinger interface {
	Ping(context.Context) error
}

type readinessCircuited interface {
	CircuitState() resilience.State
}

func handleReadiness(cfg *config.Config, db any, llmClient *llm.Client, asrClient *asr.Client, synthesizer speechSynthesizer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		response := readinessResponse{Status: "ready", Components: map[string]readinessComponent{}}

		if pinger, ok := db.(readinessPinger); ok && pinger != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
			err := pinger.Ping(ctx)
			cancel()
			if err != nil {
				response.Components["postgres"] = readinessComponent{Status: "unavailable", Detail: "ping failed"}
				response.Status = "unavailable"
			} else {
				response.Components["postgres"] = readinessComponent{Status: "ok"}
			}
		} else {
			response.Components["postgres"] = readinessComponent{Status: "skipped", Detail: "memory store"}
		}

		llmConfigured := cfg != nil && strings.TrimSpace(cfg.MiMoAPIKey) != "" && strings.TrimSpace(cfg.MiMoBaseURL) != ""
		llmComponent := readinessComponent{Status: "ok"}
		if !llmConfigured {
			llmComponent = readinessComponent{Status: "degraded", Detail: "not configured"}
		} else if state, ok := circuitFrom(llmClient); ok {
			llmComponent.Circuit = string(state)
			if state == resilience.StateOpen {
				llmComponent.Status = "degraded"
			}
		}
		response.Components["llm"] = llmComponent
		if response.Status == "ready" && !llmConfigured && cfg != nil && strings.EqualFold(cfg.Environment, "production") {
			response.Status = "unavailable"
		}

		asrConfigured := cfg != nil && strings.TrimSpace(cfg.MiMoAPIKey) != ""
		asrComponent := readinessComponent{Status: "ok"}
		if !asrConfigured {
			asrComponent = readinessComponent{Status: "degraded", Detail: "not configured"}
		} else if state, ok := circuitFrom(asrClient); ok {
			asrComponent.Circuit = string(state)
			if state == resilience.StateOpen {
				asrComponent.Status = "degraded"
			}
		}
		response.Components["asr"] = asrComponent

		ttsConfigured := cfg != nil && strings.TrimSpace(cfg.BreezeAPIKey) != ""
		ttsComponent := readinessComponent{Status: "ok", Detail: "breezeblue"}
		if !ttsConfigured {
			ttsComponent = readinessComponent{Status: "degraded", Detail: "not configured; text fallback"}
		} else if state, ok := circuitFrom(synthesizer); ok {
			ttsComponent.Circuit = string(state)
			if state == resilience.StateOpen {
				ttsComponent.Status = "degraded"
			}
		}
		response.Components["tts"] = ttsComponent

		if response.Status == "ready" && !llmConfigured {
			response.Status = "degraded"
		}
		w.Header().Set("Content-Type", "application/json")
		if response.Status == "unavailable" {
			w.WriteHeader(http.StatusServiceUnavailable)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		_ = json.NewEncoder(w).Encode(response)
	}
}

func circuitFrom(value any) (resilience.State, bool) {
	if value == nil {
		return "", false
	}
	reflected := reflect.ValueOf(value)
	if reflected.Kind() == reflect.Pointer && reflected.IsNil() {
		return "", false
	}
	circuited, ok := value.(readinessCircuited)
	if !ok {
		return "", false
	}
	return circuited.CircuitState(), true
}
