package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"qiuqiu/internal/companion"
	log "qiuqiu/internal/observability"
	"qiuqiu/internal/relationship"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

func str(m map[string]interface{}, key string) string {
	v, _ := m[key].(string)
	return v
}

func fallbackString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func sendJSON(conn *websocket.Conn, msg interface{}) {
	data, err := json.Marshal(msg)
	if err != nil {
		log.Printf("sendJSON marshal error: %v", err)
		return
	}
	conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
		log.Printf("sendJSON write error: %v", err)
	}
}

type wsWriter struct {
	mu   sync.Mutex
	conn *websocket.Conn
}

func resolveWebAppDir() string {
	candidates := []string{
		strings.TrimSpace(os.Getenv("QIUQIU_WEB_DIR")),
		"../client/build/web",
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if info, err := os.Stat(filepath.Join(candidate, "index.html")); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return "../client/build/web"
}

func (reader apiSportsScheduleReader) TodayFixtures(ctx context.Context) ([]companion.ScheduleMatch, error) {
	fixtures, err := reader.client.GetTodayFixturesContext(ctx)
	if err != nil {
		return nil, err
	}
	matches := make([]companion.ScheduleMatch, 0, len(fixtures))
	for _, fixture := range fixtures {
		matches = append(matches, companion.ScheduleMatch{
			HomeTeam: fixture.HomeTeam,
			AwayTeam: fixture.AwayTeam,
			Status:   fixture.Status,
		})
	}
	return matches, nil
}

func (reader apiSportsScheduleReader) Search(ctx context.Context, request companion.ScheduleSearchRequest) (companion.ScheduleSearchResult, error) {
	client, ok := reader.client.(scheduleFixturesClient)
	if !ok {
		return companion.ScheduleSearchResult{}, fmt.Errorf("schedule date-range search is unavailable")
	}
	fixtures, err := client.GetFixturesContext(ctx, request.From, request.To, request.Timezone)
	if err != nil {
		return companion.ScheduleSearchResult{}, err
	}
	result := companion.ScheduleSearchResult{
		Fixtures:  make([]companion.ScheduleMatch, 0, len(fixtures)),
		Source:    "api-sports",
		FetchedAt: time.Now().UTC(),
		Freshness: "fresh",
	}
	for _, fixture := range fixtures {
		if competition := strings.TrimSpace(request.Competition); competition != "" &&
			!strings.Contains(strings.ToLower(fixture.Competition), strings.ToLower(competition)) {
			continue
		}
		var homeScore, awayScore *int
		if fixture.HomeGoalKnown && fixture.AwayGoalKnown {
			home, away := fixture.HomeGoal, fixture.AwayGoal
			homeScore, awayScore = &home, &away
		}
		result.Fixtures = append(result.Fixtures, companion.ScheduleMatch{
			FixtureID:   strconv.Itoa(fixture.ID),
			HomeTeam:    fixture.HomeTeam,
			AwayTeam:    fixture.AwayTeam,
			Competition: fixture.Competition,
			KickoffAt:   fixture.KickoffAt,
			Status:      fixture.Status,
			HomeScore:   homeScore,
			AwayScore:   awayScore,
			Source:      fixture.Source,
			Freshness:   fixture.Freshness,
		})
	}
	return result, nil
}

type voiceSessionResult struct {
	Text           string
	Reply          string
	Trace          companion.Trace
	Presentation   relationship.PresentationPlan
	ScheduleLookup *companion.ScheduleLookup
	AudioData      []byte
	AudioMIME      string
	ASRError       string
	TTSError       string
}

var submittedUserSignals = newSignalDeduper(userSignalDedupeTTL, userSignalDedupeMaxEntries)

func (resetter demoStateResetter) Reset(matchID string) error {
	if resetter.traces != nil {
		if err := resetter.traces.Reset(matchID); err != nil {
			return err
		}
	}
	if resetter.relationships != nil {
		if err := resetter.relationships.ResetMatch(matchID); err != nil {
			return err
		}
	}
	if resetter.observations != nil {
		return resetter.observations.ResetMatch(context.Background(), matchID)
	}
	return nil
}

func (w *wsWriter) SendJSON(msg interface{}) error {
	data, err := json.Marshal(msg)
	if err != nil {
		log.Printf("ws marshal error: %v", err)
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := w.conn.WriteMessage(websocket.TextMessage, data); err != nil {
		log.Printf("ws write error: %v", err)
		return err
	}
	return nil
}

func (w *wsWriter) SendBinary(data []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := w.conn.WriteMessage(websocket.BinaryMessage, data); err != nil {
		log.Printf("ws binary write error: %v", err)
	}
}

func (w *wsWriter) SendAudio(meta interface{}, data []byte) error {
	encoded, err := json.Marshal(meta)
	if err != nil {
		log.Printf("ws audio metadata marshal error: %v", err)
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := w.conn.WriteMessage(websocket.TextMessage, encoded); err != nil {
		log.Printf("ws audio metadata write error: %v", err)
		return err
	}
	w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := w.conn.WriteMessage(websocket.BinaryMessage, data); err != nil {
		log.Printf("ws audio write error: %v", err)
		return err
	}
	return nil
}

func (w *wsWriter) Ping() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return w.conn.WriteMessage(websocket.PingMessage, nil)
}
