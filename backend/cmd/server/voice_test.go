package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/asr"
	"qiuqiu/internal/companion"
	"qiuqiu/internal/config"
	"qiuqiu/internal/interaction"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/observation"
	"qiuqiu/internal/relationship"
	"qiuqiu/internal/tts"
)

func TestConfiguredSpeechSynthesizerRestrictsRuntimeMockToDevelopment(t *testing.T) {
	t.Setenv("QIUQIU_RUNTIME_TTS", "1")

	development := configuredSpeechSynthesizer(&config.Config{Environment: "development"})
	if development == nil {
		t.Fatal("development runtime TTS mock was not configured")
	}
	result, err := development.Synthesize(context.Background(), "测试", tts.VoiceOpts{})
	if err != nil || len(result.AudioData) == 0 {
		t.Fatalf("development runtime TTS mock failed: result=%+v err=%v", result, err)
	}
	if result.MimeType != "audio/wav" || len(result.AudioData) < 12 || !bytes.Equal(result.AudioData[:4], []byte("RIFF")) || !bytes.Equal(result.AudioData[8:12], []byte("WAVE")) {
		t.Fatalf("development runtime TTS fixture must be playable WAV: result=%+v", result)
	}
	// MiMo key 在手时返回真 adapter，同为 seam 实现——供应商选择只发生
	// 在这一处工厂里。
	if real := configuredSpeechSynthesizer(&config.Config{MiMoAPIKey: "key"}); real == nil {
		t.Fatal("MiMo key must configure the real tts adapter")
	}

	if production := configuredSpeechSynthesizer(&config.Config{Environment: "production"}); production != nil {
		t.Fatal("production must not enable runtime TTS mock")
	}
	if testEnvironment := configuredSpeechSynthesizer(&config.Config{Environment: "test"}); testEnvironment != nil {
		t.Fatal("non-development environments must not enable runtime TTS mock")
	}
}

func TestConfiguredSpeechRecognizerUsesConfiguredProvider(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("api-key") != "configured-key" {
			t.Errorf("provider authorization = %q", r.Header.Get("api-key"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"真实供应商终稿"}}]}`))
	}))
	defer server.Close()
	client := configuredSpeechRecognizer(&config.Config{
		Environment: "development", MiMoAPIKey: "configured-key", MiMoBaseURL: server.URL,
	})
	result, err := client.Transcribe(context.Background(), []byte{0, 0}, nil)
	if err != nil || result.Text != "真实供应商终稿" || result.Provider != "mimo" {
		t.Fatalf("configured provider must take precedence: result=%+v err=%v", result, err)
	}
}

func TestPCMToWavUsesRecorderSampleRate(t *testing.T) {
	wav := pcmToWav([]byte{0, 0, 1, 0})
	if got := binary.LittleEndian.Uint32(wav[24:28]); got != 16000 {
		t.Fatalf("sample rate = %d, want 16000", got)
	}
	if got := binary.LittleEndian.Uint32(wav[28:32]); got != 32000 {
		t.Fatalf("byte rate = %d, want 32000", got)
	}
}

func TestEvalVoiceSessionTextAndMockASRReachCompanion(t *testing.T) {
	agent := seededVoiceAgent(t, "voice-session-eval")

	textResult, err := handleVoiceSession(context.Background(), agent, nil, nil, "voice-session-eval", "user-1", "现在几比几？", "", fixedVoiceTime())
	if err != nil {
		t.Fatalf("text handleVoiceSession error: %v", err)
	}
	if !strings.Contains(textResult.Reply, "1-0") {
		t.Fatalf("expected text path to reach companion status answer, got %q", textResult.Reply)
	}

	audio := base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4})
	voiceResult, err := handleVoiceSession(context.Background(), agent, asr.NewMockClient("刚才谁助攻？"), tts.NewMockClient([]byte("mp3")), "voice-session-eval", "user-1", "", audio, fixedVoiceTime())
	if err != nil {
		t.Fatalf("voice handleVoiceSession error: %v", err)
	}
	if !strings.Contains(voiceResult.Reply, "Fabian") || !strings.Contains(voiceResult.Reply, "Yamal") {
		t.Fatalf("expected mock voice path to answer assist facts, got %q", voiceResult.Reply)
	}
	if string(voiceResult.AudioData) != "mp3" || voiceResult.AudioMIME != "audio/mpeg" {
		t.Fatalf("expected TTS audio result, got %+v", voiceResult)
	}
	if voiceResult.Trace.Voice == nil || voiceResult.Trace.Voice.ASRStatus != "ok" || voiceResult.Trace.Voice.TTSStatus != "ok" {
		t.Fatalf("expected voice trace metadata, got %+v", voiceResult.Trace.Voice)
	}
	if voiceResult.Trace.Voice.TTSByteCount != 3 || voiceResult.Trace.Voice.ASRText != "刚才谁助攻？" {
		t.Fatalf("unexpected voice trace values: %+v", voiceResult.Trace.Voice)
	}
}

func TestStreamingTranscriptReachesCompanionWithASRTraceMetadata(t *testing.T) {
	agent := seededVoiceAgent(t, "streaming-voice-eval")
	result, err := handleTranscribedVoiceSessionWithSignalIDOptions(
		context.Background(),
		agent,
		nil,
		"streaming-voice-eval",
		"user-1",
		"现在比分多少？",
		"mimo",
		fixedVoiceTime(),
		"signal-stream-1",
		voiceSessionOptions{},
	)
	if err != nil {
		t.Fatalf("handleTranscribedVoiceSessionWithSignalIDOptions: %v", err)
	}
	if !strings.Contains(result.Reply, "1-0") {
		t.Fatalf("streaming transcript did not reach companion: %+v", result)
	}
	if result.Trace.Voice == nil {
		t.Fatalf("streaming trace identity = %+v", result.Trace)
	}
	if result.Trace.Voice.ASRStatus != "ok" || result.Trace.Voice.ASRText != "现在比分多少？" || result.Trace.Voice.ASRProvider != "mimo" {
		t.Fatalf("streaming ASR trace metadata = %+v", result.Trace.Voice)
	}
}

func TestProgressiveVoiceSessionReturnsPendingScheduleLookup(t *testing.T) {
	agent := companion.NewAgent(companion.NewStoreMemoryTools(matchstate.NewStore())).WithScheduleReader(voiceScheduleReader{})
	result, err := handleTranscribedVoiceSessionWithSignalIDOptions(
		context.Background(),
		agent,
		nil,
		"progressive-schedule-voice",
		"user-1",
		"明天有什么比赛？",
		"mimo",
		time.Now().UTC(),
		"signal-progressive-schedule",
		voiceSessionOptions{ProgressiveSchedule: true},
	)
	if err != nil {
		t.Fatalf("handleTranscribedVoiceSessionWithSignalIDOptions: %v", err)
	}
	if result.ScheduleLookup == nil || result.ScheduleLookup.ParentTraceID != result.Trace.ID {
		t.Fatalf("progressive voice result = %+v", result)
	}
	if result.Reply == "" {
		t.Fatal("progressive voice session did not return an acknowledgement")
	}
}

func TestVoiceSessionUsesClientTimezoneForScheduleSearch(t *testing.T) {
	reader := &voiceTimezoneScheduleReader{}
	agent := companion.NewAgent(companion.NewStoreMemoryTools(matchstate.NewStore())).WithScheduleReader(reader)
	now := time.Date(2026, 7, 23, 18, 0, 0, 0, time.UTC)

	_, err := handleTranscribedVoiceSessionWithSignalIDOptions(
		context.Background(),
		agent,
		nil,
		"timezone-schedule-voice",
		"user-1",
		"明天有什么比赛？",
		"mimo",
		now,
		"signal-timezone-schedule",
		voiceSessionOptions{Timezone: "Asia/Shanghai"},
	)
	if err != nil {
		t.Fatalf("handleTranscribedVoiceSessionWithSignalIDOptions: %v", err)
	}
	if reader.lastRequest.Timezone != "Asia/Shanghai" {
		t.Fatalf("schedule timezone = %q, want Asia/Shanghai", reader.lastRequest.Timezone)
	}
	wantFrom := time.Date(2026, 7, 25, 0, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	if !reader.lastRequest.From.Equal(wantFrom) {
		t.Fatalf("schedule from = %s, want %s", reader.lastRequest.From, wantFrom)
	}
}

func TestEvalVoiceSessionASRFallbackAndFailuresDoNotBreakText(t *testing.T) {
	agent := seededVoiceAgent(t, "voice-fallback-eval")
	audio := base64.StdEncoding.EncodeToString([]byte{1, 2, 3, 4})

	fallback, err := handleVoiceSession(context.Background(), agent, failingASR{}, nil, "voice-fallback-eval", "user-1", "刚才谁助攻？", audio, fixedVoiceTime())
	if err != nil {
		t.Fatalf("text fallback should still answer after ASR error: %v", err)
	}
	if fallback.ASRError == "" || !strings.Contains(fallback.Reply, "Fabian") {
		t.Fatalf("expected ASR error plus text reply, got %+v", fallback)
	}

	_, err = handleVoiceSession(context.Background(), agent, failingASR{}, nil, "voice-fallback-eval", "user-1", "", audio, fixedVoiceTime())
	if err == nil {
		t.Fatalf("pure audio should fail when ASR fails and no text fallback exists")
	}

	ttsFallback, err := handleVoiceSession(context.Background(), agent, nil, failingTTS{}, "voice-fallback-eval", "user-1", "刚才谁助攻？", "", fixedVoiceTime())
	if err != nil {
		t.Fatalf("TTS failure should not break text reply: %v", err)
	}
	if ttsFallback.TTSError == "" || !strings.Contains(ttsFallback.Reply, "Fabian") {
		t.Fatalf("expected TTS error plus text reply, got %+v", ttsFallback)
	}
	if ttsFallback.Trace.Voice == nil || ttsFallback.Trace.Voice.TTSStatus != "failed" {
		t.Fatalf("expected failed TTS metadata, got %+v", ttsFallback.Trace.Voice)
	}
}

func TestEvalVoicePlaybackStatusAppendsInteractionLedger(t *testing.T) {
	store := matchstate.NewStore()
	matchID := "voice-playback-eval"
	if _, _, err := store.SetConfig(matchID, matchstate.MatchConfig{HomeTeam: "Spain", AwayTeam: "Germany"}); err != nil {
		t.Fatalf("SetConfig error: %v", err)
	}
	if _, _, err := store.Create(matchID, matchstate.MatchEvent{
		EventType:   "goal",
		Clock:       "24:10",
		TeamID:      "home",
		TeamName:    "Spain",
		PlayerName:  "Pedri",
		Score:       matchstate.Score{Home: 1, Away: 0},
		Description: "Pedri scores.",
		Participants: []matchstate.Participant{
			{Role: "assist", Name: "Fabian"},
			{Role: "pre_assist", Name: "Yamal"},
		},
	}); err != nil {
		t.Fatalf("Create goal error: %v", err)
	}
	tools := companion.NewStoreMemoryTools(store)
	ledger := interaction.NewMemoryLedger()
	agent := companion.NewAgent(tools).WithInteractionLedger(ledger)
	result, err := handleVoiceSession(context.Background(), agent, nil, tts.NewMockClient([]byte("mp3")), matchID, "user-1", "刚才谁助攻？", "", fixedVoiceTime())
	if err != nil {
		t.Fatalf("handleVoiceSession error: %v", err)
	}
	if err := recordPlaybackStatus(context.Background(), tools, agent, matchID, result.Trace.ID, "user-1", "started"); err != nil {
		t.Fatalf("recordPlaybackStatus error: %v", err)
	}
	if err := recordPlaybackStatus(context.Background(), tools, agent, matchID, result.Trace.ID, "user-1", "ended"); err != nil {
		t.Fatalf("recordPlaybackStatus ended error: %v", err)
	}
	events, err := ledger.List(context.Background(), "user-1", matchID, 100)
	if err != nil {
		t.Fatalf("List interaction ledger: %v", err)
	}
	turns := interaction.ProjectTurns(events)
	if len(turns) != 1 || len(turns[0].PlaybackStates) != 2 || turns[0].PlaybackStates[0] != "started" || turns[0].PlaybackStates[1] != "ended" {
		t.Fatalf("playback projection = %+v", turns)
	}
	trace, err := tools.GetTrace(context.Background(), matchID, result.Trace.ID)
	if err != nil {
		t.Fatalf("GetTrace error: %v", err)
	}
	if trace.Voice != nil && trace.Voice.PlaybackStatus != "" {
		t.Fatalf("immutable trace was overwritten: %+v", trace.Voice)
	}
}

func TestPlaybackTraceStatusKeepsMutedSkipDistinctFromFailure(t *testing.T) {
	if got := playbackTraceStatus("skipped"); got != "skipped" {
		t.Fatalf("skipped playback status = %q", got)
	}
	if got := playbackTraceStatus("blocked"); got != "blocked:autoplay" {
		t.Fatalf("blocked playback status = %q", got)
	}
	if got := playbackTraceStatus("error"); got != "failed:error" {
		t.Fatalf("error playback status = %q", got)
	}
}

func TestPlaybackStatusRejectsDifferentUser(t *testing.T) {
	store := matchstate.NewStore()
	tools := companion.NewStoreMemoryTools(store)
	agent := companion.NewAgent(tools)
	trace := companion.Trace{
		ID: "trace-owner-test", MatchID: "match-owner-test", UserID: "user-1", Input: "hello", Output: "hi", CreatedAt: fixedVoiceTime(),
	}
	if err := tools.WriteTrace(context.Background(), trace); err != nil {
		t.Fatalf("WriteTrace: %v", err)
	}
	if err := recordPlaybackStatus(context.Background(), tools, agent, trace.MatchID, trace.ID, "user-2", "ok"); err == nil {
		t.Fatal("playback update from a different user was accepted")
	}
	stored, err := tools.GetTrace(context.Background(), trace.MatchID, trace.ID)
	if err != nil {
		t.Fatalf("GetTrace: %v", err)
	}
	if stored.Voice != nil {
		t.Fatalf("mismatched playback changed trace: %+v", stored.Voice)
	}
}

func TestDisplayedFirstMeetingReplyMarksGreetingDelivered(t *testing.T) {
	store := matchstate.NewStore()
	tools := companion.NewStoreMemoryTools(store)
	repository := relationship.NewMemoryRepository()
	agent := companion.NewAgent(tools).WithDirector(relationship.NewDirector(repository))
	trace := companion.Trace{
		ID: "trace-first-meeting-display", MatchID: "match-1", UserID: "user-1", Input: "first_meeting", Output: "hello",
		Reason: "first_meeting_welcome", CreatedAt: fixedVoiceTime(),
	}
	if err := tools.WriteTrace(context.Background(), trace); err != nil {
		t.Fatalf("WriteTrace: %v", err)
	}
	if err := recordDisplayedReply(context.Background(), tools, agent, trace.MatchID, trace.ID, trace.UserID, fixedVoiceTime()); err != nil {
		t.Fatalf("recordDisplayedReply: %v", err)
	}
	state, err := repository.Load(context.Background(), trace.UserID, trace.MatchID)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if state.Relationship.GreetingDeliveredAt == nil || state.Match.PlaybackState != "text_delivered" {
		t.Fatalf("display acknowledgement was not persisted: %+v", state)
	}
}

func TestReplyContextActiveRejectsCanceledTurns(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	if !replyContextActive(ctx) {
		t.Fatal("active context rejected")
	}
	cancel()
	if replyContextActive(ctx) {
		t.Fatal("canceled context accepted")
	}
}

func TestVoiceTurnRefreshesOnceWhenCriticalFactChanges(t *testing.T) {
	snapshots := []matchstate.Snapshot{
		{},
		{KeyEvents: []matchstate.MatchEvent{{ID: "goal-1", EventType: "goal"}}},
	}
	snapshotCall := 0
	generationCall := 0
	suppressedObservationID := ""
	result, err := handleVoiceTurnWithFactRefresh(
		func() matchstate.Snapshot {
			index := snapshotCall
			if index >= len(snapshots) {
				index = len(snapshots) - 1
			}
			snapshotCall++
			return snapshots[index]
		},
		func(text, audio, factRefresh string) (voiceSessionResult, error) {
			generationCall++
			if generationCall == 1 {
				return voiceSessionResult{
					Text: "刚才谁进球？", Reply: "还没有进球。",
					Trace: companion.Trace{Observation: &observation.PendingObservation{ID: "obs-refresh"}},
				}, nil
			}
			if text != "刚才谁进球？" || audio != "" || factRefresh == "" {
				t.Fatalf("refresh input = %q/%q/%q, want recognized text, no audio and fact revision", text, audio, factRefresh)
			}
			return voiceSessionResult{Text: text, Reply: "萨拉赫刚刚进球了。"}, nil
		},
		func(observationID string) bool {
			suppressedObservationID = observationID
			return true
		},
		"",
		"encoded-audio",
	)
	if err != nil {
		t.Fatalf("handleVoiceTurnWithFactRefresh error: %v", err)
	}
	if generationCall != 2 || result.Reply != "萨拉赫刚刚进球了。" || suppressedObservationID != "obs-refresh" {
		t.Fatalf("expected one refreshed answer, calls=%d result=%+v", generationCall, result)
	}
	if result.Trace.Observation == nil || result.Trace.Observation.ID != "obs-refresh" {
		t.Fatalf("refreshed trace lost original observation: %+v", result.Trace)
	}
}

func TestVoiceTurnRefreshesWhenCriticalFactRevisionChanges(t *testing.T) {
	snapshots := []matchstate.Snapshot{
		{KeyEvents: []matchstate.MatchEvent{{ID: "goal-1", EventType: "goal", FactRevision: 1, FactStatus: matchstate.FactStatusConfirmed}}},
		{KeyEvents: []matchstate.MatchEvent{{ID: "goal-1", EventType: "goal_cancelled", FactRevision: 2, FactStatus: matchstate.FactStatusReconciled}}},
	}
	snapshotCall := 0
	generationCall := 0
	result, err := handleVoiceTurnWithFactRefresh(
		func() matchstate.Snapshot {
			index := snapshotCall
			if index >= len(snapshots) {
				index = len(snapshots) - 1
			}
			snapshotCall++
			return snapshots[index]
		},
		func(text, audio, factRefresh string) (voiceSessionResult, error) {
			generationCall++
			if generationCall == 1 {
				return voiceSessionResult{Text: "这个球算吗？", Reply: "算，进球有效。"}, nil
			}
			return voiceSessionResult{Text: text, Reply: "不算，进球已取消。"}, nil
		},
		nil,
		"这个球算吗？",
		"",
	)
	if err != nil {
		t.Fatalf("handleVoiceTurnWithFactRefresh error: %v", err)
	}
	if generationCall != 2 || result.Reply != "不算，进球已取消。" {
		t.Fatalf("critical revision did not refresh answer: calls=%d result=%+v", generationCall, result)
	}
}

func seededVoiceAgent(t *testing.T, matchID string) *companion.Agent {
	t.Helper()
	store := matchstate.NewStore()
	if _, _, err := store.SetConfig(matchID, matchstate.MatchConfig{HomeTeam: "Spain", AwayTeam: "Germany"}); err != nil {
		t.Fatalf("SetConfig error: %v", err)
	}
	if _, _, err := store.Create(matchID, matchstate.MatchEvent{
		EventType:   "goal",
		Period:      "first_half",
		Clock:       "24:10",
		TeamID:      "home",
		TeamName:    "Spain",
		PlayerName:  "Pedri",
		Score:       matchstate.Score{Home: 1, Away: 0},
		Description: "Pedri scores.",
		Participants: []matchstate.Participant{
			{Role: "scorer", Name: "Pedri", TeamID: "home", TeamName: "Spain"},
			{Role: "assist", Name: "Fabian", TeamID: "home", TeamName: "Spain"},
			{Role: "pre_assist", Name: "Yamal", TeamID: "home", TeamName: "Spain"},
		},
	}); err != nil {
		t.Fatalf("Create goal error: %v", err)
	}
	return companion.NewAgent(companion.NewStoreMemoryTools(store))
}

type failingASR struct{}

func (failingASR) Transcribe(ctx context.Context, audio []byte, hints []string) (*asr.Result, error) {
	_ = ctx
	_ = audio
	_ = hints
	return nil, errors.New("asr unavailable")
}

type failingTTS struct{}

func (failingTTS) Synthesize(ctx context.Context, text string, opts tts.VoiceOpts) (*tts.SynthesizeResult, error) {
	_ = ctx
	_ = text
	_ = opts
	return nil, errors.New("tts unavailable")
}

func (failingTTS) SynthesizeStream(context.Context, string, tts.VoiceOpts) (<-chan []byte, error) {
	return nil, tts.ErrNotSupported
}

type voiceScheduleReader struct{}

func (voiceScheduleReader) TodayFixtures(context.Context) ([]companion.ScheduleMatch, error) {
	return nil, nil
}

func (voiceScheduleReader) Search(context.Context, companion.ScheduleSearchRequest) (companion.ScheduleSearchResult, error) {
	return companion.ScheduleSearchResult{}, nil
}

type voiceTimezoneScheduleReader struct {
	lastRequest companion.ScheduleSearchRequest
}

func (reader *voiceTimezoneScheduleReader) TodayFixtures(context.Context) ([]companion.ScheduleMatch, error) {
	return nil, nil
}

func (reader *voiceTimezoneScheduleReader) Search(_ context.Context, request companion.ScheduleSearchRequest) (companion.ScheduleSearchResult, error) {
	reader.lastRequest = request
	return companion.ScheduleSearchResult{}, nil
}

func fixedVoiceTime() time.Time {
	return time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC)
}
