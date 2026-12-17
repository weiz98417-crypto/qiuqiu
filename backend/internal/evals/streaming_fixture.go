package evals

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/conversation"
	"qiuqiu/internal/relationship"
	"qiuqiu/internal/tts"
)

type evalStreamingSink struct {
	mu       sync.Mutex
	replies  []conversation.ReplyDelivery
	audio    []conversation.AudioDelivery
	statuses []conversation.DeliveryStatus
	starts   []conversation.StreamStart
	chunks   []conversation.StreamChunkDelivery
	ends     []conversation.StreamEnd
}

func (sink *evalStreamingSink) DeliverReply(_ context.Context, delivery conversation.ReplyDelivery) error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.replies = append(sink.replies, delivery)
	return nil
}

func (sink *evalStreamingSink) DeliverAudio(_ context.Context, delivery conversation.AudioDelivery) error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.audio = append(sink.audio, delivery)
	return nil
}

func (sink *evalStreamingSink) DeliverStatus(_ context.Context, status conversation.DeliveryStatus) error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.statuses = append(sink.statuses, status)
	return nil
}

func (sink *evalStreamingSink) DeliverStreamStart(_ context.Context, start conversation.StreamStart) error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.starts = append(sink.starts, start)
	return nil
}

func (sink *evalStreamingSink) DeliverStreamChunk(_ context.Context, chunk conversation.StreamChunkDelivery) error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.chunks = append(sink.chunks, chunk)
	return nil
}

func (sink *evalStreamingSink) DeliverStreamEnd(_ context.Context, end conversation.StreamEnd) error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.ends = append(sink.ends, end)
	return nil
}

func (sink *evalStreamingSink) snapshot() (replies []conversation.ReplyDelivery, audio []conversation.AudioDelivery, statuses []conversation.DeliveryStatus, starts []conversation.StreamStart, chunks []conversation.StreamChunkDelivery, ends []conversation.StreamEnd) {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	return append([]conversation.ReplyDelivery(nil), sink.replies...), append([]conversation.AudioDelivery(nil), sink.audio...),
		append([]conversation.DeliveryStatus(nil), sink.statuses...), append([]conversation.StreamStart(nil), sink.starts...),
		append([]conversation.StreamChunkDelivery(nil), sink.chunks...), append([]conversation.StreamEnd(nil), sink.ends...)
}

type evalStreamingSynth struct {
	scenario string
	mu       sync.Mutex
	calls    int
}

func (stub *evalStreamingSynth) SynthesizeResponse(context.Context, string, relationship.PresentationPlan) (conversation.SynthesizedAudio, error) {
	return conversation.SynthesizedAudio{}, errors.New("eval fixture only supports streaming")
}

func evalPCM(durationMs int, amplitude float64) []byte {
	samples := tts.StreamSampleRate * durationMs / 1000
	pcm := make([]byte, samples*2)
	for index := 0; index < samples; index++ {
		value := int16(amplitude * math.Sin(float64(index)*0.18) * 32767)
		binary.LittleEndian.PutUint16(pcm[index*2:], uint16(value))
	}
	return pcm
}

func timelineFor(audio []byte, text string, words []tts.WordTimestamp) *conversation.SpeechTimeline {
	timeline := tts.BuildLipsyncTimeline(audio, text, words)
	return &conversation.SpeechTimeline{FrameMS: timeline.FrameMS, Frames: timeline.Frames, DurationMS: timeline.DurationMs}
}

func (stub *evalStreamingSynth) StreamResponse(ctx context.Context, text string, _ relationship.PresentationPlan) (<-chan conversation.SynthesizedSpeechChunk, error) {
	stub.mu.Lock()
	stub.calls++
	stub.mu.Unlock()
	if stub.scenario == "tts_fallback" {
		return nil, errors.New("tts stream error 502: upstream failed")
	}
	segments := tts.SplitReply(text)
	if len(segments) == 0 {
		return nil, fmt.Errorf("empty reply text")
	}
	ch := make(chan conversation.SynthesizedSpeechChunk, 16)
	go func() {
		defer close(ch)
		for index, segment := range segments {
			first := evalPCM(60, 0.6)
			second := evalPCM(40, 0.3)
			firstTimeline := timelineFor(first, segment, []tts.WordTimestamp{{Index: 0, Word: segment, Start: 0, End: 0.06}})
			if stub.scenario == "interrupted" && index == 0 {
				select {
				case ch <- conversation.SynthesizedSpeechChunk{SegmentIndex: index, ChunkIndex: 0, Audio: first, Lipsync: firstTimeline}:
				case <-ctx.Done():
					return
				}
				<-ctx.Done()
				return
			}
			select {
			case ch <- conversation.SynthesizedSpeechChunk{
				SegmentIndex: index, ChunkIndex: 0, Audio: first, Lipsync: firstTimeline,
			}:
			case <-ctx.Done():
				return
			}
			select {
			case ch <- conversation.SynthesizedSpeechChunk{
				SegmentIndex: index, ChunkIndex: 1, StartMs: 60, FinalChunk: true,
				Audio: second, Lipsync: timelineFor(second, segment, nil),
			}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}

type evalDeliveryTracker struct {
	core *conversation.DeliveryTracker
}

func newEvalDeliveryTracker() *evalDeliveryTracker {
	return &evalDeliveryTracker{core: conversation.NewDeliveryTracker(nil)}
}

func (tracker *evalDeliveryTracker) TrackWithPolicy(trace companion.Trace, userID, matchID, deliveryKey string, critical bool, ttl time.Duration) error {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	return tracker.core.Plan(conversation.DeliveryRecord{
		Key: trace.ID, TraceID: trace.ID, UserID: userID, MatchID: matchID, DeliveryKey: deliveryKey,
		State: conversation.DeliveryPlanned, Critical: critical, ExpiresAt: now.Add(ttl), UpdatedAt: now,
	}, nil)
}

func (tracker *evalDeliveryTracker) Transition(key string, state conversation.DeliveryState, at time.Time) error {
	return tracker.core.Transition(key, state, at)
}

func (tracker *evalDeliveryTracker) Lookup(key string) (conversation.DeliveryRecord, bool) {
	return tracker.core.Ledger().Get(key)
}

func (tracker *evalDeliveryTracker) LookupByDeliveryKey(deliveryKey string) (conversation.DeliveryRecord, bool) {
	return tracker.core.Ledger().FindByDeliveryKey(deliveryKey)
}

func runVoiceStreamingFixture(ctx context.Context, spec VoiceStreamingFixture) StepResult {
	startedAt := time.Now()
	step := StepResult{ID: "voice-streaming:" + spec.Scenario, Kind: "streaming"}
	fail := func(category, message string) {
		step.Failures = append(step.Failures, Failure{Category: category, Message: message})
	}
	sink := &evalStreamingSink{}
	synth := &evalStreamingSynth{scenario: spec.Scenario}
	tracker := newEvalDeliveryTracker()
	var mediaMu sync.Mutex
	var media []conversation.MediaDeliveryEvent
	service := conversation.NewResponseDeliveryService(sink, synth, tracker, conversation.MediaDeliveryRecorderFunc(func(_ context.Context, event conversation.MediaDeliveryEvent) error {
		mediaMu.Lock()
		media = append(media, event)
		mediaMu.Unlock()
		return nil
	}))
	service.EnableStreaming()
	request := conversation.ResponseDeliveryRequest{
		Reply: spec.Reply, Trace: companion.Trace{ID: "trace-eval-stream-" + spec.Scenario, UserID: "eval-stream-user", MatchID: "eval-stream-match"},
		Source: "eval", DeliveryKey: "eval-stream-" + spec.Scenario, TTL: time.Minute,
	}

	if spec.Scenario == "interrupted" {
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			_, err := service.Deliver(runCtx, request, nil)
			done <- err
		}()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			_, _, _, starts, chunks, _ := sink.snapshot()
			if len(starts) > 0 && len(chunks) > 0 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		_, _, _, starts, chunks, ends := sink.snapshot()
		if len(starts) == 0 || len(chunks) == 0 {
			fail("streaming", "interrupted scenario never started streaming audio")
			cancel()
			<-done
			step.LatencyMS = int(time.Since(startedAt).Milliseconds())
			return step
		}
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				fail("streaming", fmt.Sprintf("cancelled delivery error = %v, want context.Canceled", err))
			}
		case <-time.After(2 * time.Second):
			fail("streaming", "cancelled delivery did not return")
		}
		_, _, _, _, _, endsAfter := sink.snapshot()
		if len(endsAfter) != len(ends) {
			fail("streaming", "interrupted stream emitted voice_stream_end")
		}
		if record, ok := tracker.Lookup(request.Trace.ID); !ok || record.State != conversation.DeliveryInterrupted {
			fail("streaming", fmt.Sprintf("interrupted delivery record = %+v ok=%v", record, ok))
		}
		step.LatencyMS = int(time.Since(startedAt).Milliseconds())
		return step
	}

	result, err := service.Deliver(ctx, request, nil)
	if spec.Scenario == "tts_fallback" {
		if err != nil {
			fail("streaming", fmt.Sprintf("tts fallback should keep text delivery, got error: %v", err))
		}
		replies, audio, statuses, starts, chunks, ends := sink.snapshot()
		if result.AudioDelivered || result.FallbackReason == "" {
			fail("streaming", fmt.Sprintf("tts fallback result = %+v", result))
		}
		if len(replies) != 1 || replies[0].Text != spec.Reply {
			fail("streaming", fmt.Sprintf("tts fallback text replies = %+v", replies))
		}
		if len(starts) != 0 || len(chunks) != 0 || len(ends) != 0 || len(audio) != 0 {
			fail("streaming", fmt.Sprintf("tts fallback emitted audio starts=%d chunks=%d ends=%d legacy=%d", len(starts), len(chunks), len(ends), len(audio)))
		}
		sawFallbackStatus := false
		for _, status := range statuses {
			if status.State == "tts_fallback" && status.Reason != "" {
				sawFallbackStatus = true
			}
		}
		if !sawFallbackStatus {
			fail("streaming", fmt.Sprintf("tts fallback voice_status missing: %+v", statuses))
		}
		mediaMu.Lock()
		sawFailedMedia := false
		for _, event := range media {
			if event.DeliveryState == "failed" && event.Reason != "" {
				sawFailedMedia = true
			}
		}
		mediaMu.Unlock()
		if !sawFailedMedia {
			fail("streaming", "tts fallback did not record failed media reason")
		}
		step.TraceID = request.Trace.ID
		step.LatencyMS = int(time.Since(startedAt).Milliseconds())
		return step
	}

	// ordered scenario
	if err != nil {
		fail("streaming", fmt.Sprintf("ordered delivery error: %v", err))
	}
	replies, audio, _, starts, chunks, ends := sink.snapshot()
	if !result.AudioDelivered || !result.TextDelivered {
		fail("streaming", fmt.Sprintf("ordered result = %+v", result))
	}
	if len(replies) != 1 || len(audio) != 0 {
		fail("streaming", fmt.Sprintf("ordered replies=%d legacyAudio=%d", len(replies), len(audio)))
	}
	if len(starts) != 1 || starts[0].SampleRate != 24000 || starts[0].Encoding != "pcm16le" {
		fail("streaming", fmt.Sprintf("voice_stream_start = %+v", starts))
	}
	if len(ends) != 1 || ends[0].Status != "completed" {
		fail("streaming", fmt.Sprintf("voice_stream_end = %+v", ends))
	}
	segments := tts.SplitReply(spec.Reply)
	if len(segments) < 2 {
		fail("streaming", fmt.Sprintf("fixture reply should split into multiple segments, got %d", len(segments)))
	}
	if len(chunks) < len(segments) {
		fail("streaming", fmt.Sprintf("streamed chunks=%d fewer than segments=%d", len(chunks), len(segments)))
	}
	lastSegment := -1
	segmentCounts := map[int]int{}
	for _, chunk := range chunks {
		if chunk.SegmentIndex < lastSegment {
			fail("streaming", fmt.Sprintf("segment order regressed: %d after %d", chunk.SegmentIndex, lastSegment))
		}
		lastSegment = chunk.SegmentIndex
		segmentCounts[chunk.SegmentIndex]++
		if len(chunk.Audio) == 0 {
			fail("streaming", "streamed chunk missing audio")
		}
		if chunk.Lipsync == nil || chunk.Lipsync.FrameMS != 20 || len(chunk.Lipsync.Frames) == 0 {
			fail("streaming", fmt.Sprintf("streamed chunk missing lipsync timeline: segment=%d", chunk.SegmentIndex))
		}
	}
	if len(segmentCounts) != len(segments) {
		fail("streaming", fmt.Sprintf("segments streamed=%d, want %d", len(segmentCounts), len(segments)))
	}
	if result.LipsyncFrames <= 0 || result.TotalBytes <= 0 || result.ChunkCount == 0 {
		fail("streaming", fmt.Sprintf("streaming telemetry incomplete: %+v", result))
	}
	if record, ok := tracker.Lookup(request.Trace.ID); !ok || record.State != conversation.DeliveryAudioStarted {
		fail("streaming", fmt.Sprintf("ordered delivery record = %+v ok=%v", record, ok))
	}
	step.TraceID = request.Trace.ID
	step.Reply = strings.TrimSpace(spec.Reply)
	step.LatencyMS = int(time.Since(startedAt).Milliseconds())
	return step
}
