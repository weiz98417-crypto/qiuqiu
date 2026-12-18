package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"qiuqiu/internal/auth"
	"qiuqiu/internal/companion"
	"qiuqiu/internal/config"
	"qiuqiu/internal/llm"
	"qiuqiu/internal/matchstate"
	log "qiuqiu/internal/observability"
	"qiuqiu/internal/observation"
	"qiuqiu/internal/privacy"
	"qiuqiu/internal/promptbundle"
	"qiuqiu/internal/tts"
	"strings"
	"time"
)

func validAPIToken(r *http.Request, cfg *config.Config) bool {
	_, ok := operatorClaims(r, cfg)
	return ok
}

func operatorClaims(r *http.Request, cfg *config.Config) (auth.Claims, bool) {
	if cfg == nil {
		return auth.Claims{}, false
	}
	if cfg.AppToken == "" && !strings.EqualFold(cfg.Environment, "production") {
		return auth.Claims{
			Subject: "operator:development",
			Scopes: []string{
				auth.ScopeOperatorMatchWrite,
				auth.ScopeOperatorFactConfirm,
				auth.ScopeOperatorFactCorrect,
				auth.ScopeOperatorTraceRead,
			},
		}, true
	}
	token := auth.BearerToken(r.Header.Get("Authorization"))
	if !cfg.OperatorTokenMatches(token) {
		return auth.Claims{}, false
	}
	return auth.Claims{
		Subject: "operator:default",
		Scopes: []string{
			auth.ScopeOperatorMatchWrite,
			auth.ScopeOperatorFactConfirm,
			auth.ScopeOperatorFactCorrect,
			auth.ScopeOperatorTraceRead,
		},
	}, true
}

func applyCORS(w http.ResponseWriter, r *http.Request, cfg *config.Config) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" {
		if !cfg.OriginAllowedForHost(origin, r.Host) {
			http.Error(w, "origin not allowed", http.StatusForbidden)
			return false
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
	}
	w.Header().Set("Access-Control-Allow-Methods", "DELETE, GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Idempotency-Key")
	return true
}

func isDemoMatchID(matchID string) bool {
	matchID = strings.TrimSpace(matchID)
	return matchID == "test" || matchID == "operator-config-e2e" || strings.HasPrefix(matchID, "demo-")
}

func writeJSON(w http.ResponseWriter, status int, payload interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("writeJSON error: %v", err)
	}
}

func noCache(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
}

func registerDevelopmentPages(mux *http.ServeMux, environment, assetsDir string) {
	if strings.EqualFold(strings.TrimSpace(environment), "production") {
		return
	}
	for _, name := range []string{"test-expressions.html", "director-prototype.html"} {
		path := "/" + name
		file := filepath.Join(assetsDir, name)
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			noCache(w)
			http.ServeFile(w, r, file)
		})
	}
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}
}

func runPrivacyCleanup(ctx context.Context, service *privacy.Service) {
	cleanup := func() {
		cleanupCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := service.CleanupExpired(cleanupCtx); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("privacy cleanup error: %v", err)
		}
	}
	cleanup()
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cleanup()
		}
	}
}

func runObservationExpiry(ctx context.Context, coordinator observation.Coordinator) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if _, err := coordinator.Expire(ctx, now.UTC()); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("observation expiry error: %v", err)
			}
		}
	}
}

func loadRealizerPromptBundle() *promptbundle.Bundle {
	fallback := map[string]string{"realizer_system": companion.DefaultRealizerSystemPrompt}
	for _, version := range []string{"v1.1", "v1.0"} {
		for _, root := range []string{"prompts", filepath.Join("..", "prompts"), filepath.Join("..", "..", "prompts")} {
			if bundle, err := promptbundle.Load(filepath.Join(root, version), nil); err == nil {
				return bundle
			}
		}
	}
	bundle, _ := promptbundle.Load(filepath.Join("prompts", "v1.1"), fallback)
	return bundle
}

func configuredSpeechSynthesizer(cfg *config.Config) speechSynthesizer {
	if cfg == nil {
		return nil
	}
	if strings.TrimSpace(cfg.BreezeAPIKey) != "" {
		return tts.NewClient(cfg.BreezeAPIKey).
			WithBaseURL(cfg.BreezeBaseURL).
			WithModel(cfg.BreezeTTSModel).
			WithLanguage(cfg.BreezeTTSLanguage).
			WithVoice(cfg.BreezeTTSVoice).
			WithMaxConcurrency(cfg.BreezeMaxConcurrency)
	}
	if strings.EqualFold(cfg.Environment, "development") && strings.TrimSpace(os.Getenv("QIUQIU_RUNTIME_TTS")) == "1" {
		return tts.NewMockClient([]byte("qiuqiu-runtime-eval-audio"))
	}
	return nil
}

func newTextLLMClient(cfg *config.Config) *llm.Client {
	if cfg == nil || strings.TrimSpace(cfg.MiMoAPIKey) == "" {
		return nil
	}
	return llm.NewClient(cfg.MiMoBaseURL, cfg.MiMoAPIKey, cfg.MiMoModel)
}

func fallbackProactiveText(ev matchstate.MatchEvent) string {
	switch ev.EventType {
	case "goal":
		if scorer := goalScorerName(ev); scorer != "" {
			if ev.Score.Home > 0 || ev.Score.Away > 0 {
				return fmt.Sprintf("%s进了！比分来到%d比%d。", scorer, ev.Score.Home, ev.Score.Away)
			}
			return scorer + "进了！"
		}
		return "进了！这一下气氛直接被点起来了。"
	case "red_card":
		return "红牌来了，比赛走势一下子变得很微妙。"
	case "penalty":
		return "点球时刻来了，先深呼吸，这球太关键了。"
	case "var_check":
		return "VAR 介入了，这几秒真的很折磨人。"
	case "big_chance", "pressure":
		return "这波很危险，我们盯紧一点。"
	case "miss":
		return "哎呀，就差一点点，这球太可惜了。"
	case "substitution":
		subOn, subOff := substitutionNames(ev)
		teamName := strings.TrimSpace(ev.TeamName)
		if teamName == "" {
			teamName = "这边"
		}
		switch {
		case subOn != "" && subOff != "":
			return fmt.Sprintf("%s换人，%s上场，%s下场。", teamName, subOn, subOff)
		case subOn != "":
			return fmt.Sprintf("%s换人，%s上场。", teamName, subOn)
		case subOff != "":
			return fmt.Sprintf("%s换人，%s下场。", teamName, subOff)
		}
		return teamName + "正在调整人员。"
	default:
		if ev.Description != "" {
			return ev.Description
		}
		return "场上有新情况，我们一起看下去。"
	}
}

func substitutionNames(event matchstate.MatchEvent) (subOn, subOff string) {
	for _, participant := range event.Participants {
		switch participant.Role {
		case "sub_on":
			subOn = strings.TrimSpace(participant.Name)
		case "sub_off":
			subOff = strings.TrimSpace(participant.Name)
		}
	}
	return subOn, subOff
}

func goalScorerName(event matchstate.MatchEvent) string {
	if player := strings.TrimSpace(event.PlayerName); player != "" {
		return player
	}
	for _, participant := range event.Participants {
		if participant.Role == "scorer" && strings.TrimSpace(participant.Name) != "" {
			return strings.TrimSpace(participant.Name)
		}
	}
	return ""
}
