package conversation

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/relationship"
)

type streamingSinkStub struct {
	responseSinkStub
	mu       sync.Mutex
	starts   []StreamStart
	chunks   []StreamChunkDelivery
	ends     []StreamEnd
	chunkErr error
}

func (sink *streamingSinkStub) DeliverStreamStart(_ context.Context, start StreamStart) error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.starts = append(sink.starts, start)
	return nil
}

func (sink *streamingSinkStub) DeliverStreamChunk(_ context.Context, chunk StreamChunkDelivery) error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.chunks = append(sink.chunks, chunk)
	return sink.chunkErr
}

func (sink *streamingSinkStub) DeliverStreamEnd(_ context.Context, end StreamEnd) error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.ends = append(sink.ends, end)
	return nil
}

type streamingSynthStub struct {
	responseSynthesizerStub
	chunks []SynthesizedSpeechChunk
	err    error
}

func (stub *streamingSynthStub) StreamResponse(context.Context, string, relationship.PresentationPlan) (<-chan SynthesizedSpeechChunk, error) {
	if stub.err != nil {
		return nil, stub.err
	}
	ch := make(chan SynthesizedSpeechChunk, len(stub.chunks))
	for _, chunk := range stub.chunks {
		ch <- chunk
	}
	close(ch)
	return ch, nil
}

func TestResponseDeliveryStreamingReportsMetricsAndObserver(t *testing.T) {
	sink := &streamingSinkStub{}
	synth := &streamingSynthStub{chunks: []SynthesizedSpeechChunk{
		{SegmentIndex: 0, ChunkIndex: 0, StartMs: 0, Audio: []byte{1, 0, 2, 0}, Lipsync: &SpeechTimeline{FrameMS: 20, Frames: []uint8{10, 20, 30}, DurationMS: 60}},
		{SegmentIndex: 0, ChunkIndex: 1, StartMs: 40, FinalChunk: true, Audio: []byte{3, 0}, Lipsync: &SpeechTimeline{FrameMS: 20, Frames: []uint8{40, 50}, DurationMS: 40}},
		{SegmentIndex: 1, ChunkIndex: 0, StartMs: 0, FinalChunk: true, Audio: []byte{4, 0}, Lipsync: &SpeechTimeline{FrameMS: 20, Frames: []uint8{60}, DurationMS: 20}},
	}}
	tracker := newResponseTrackerStub()
	service := NewResponseDeliveryService(sink, synth, tracker, nil)
	service.EnableStreaming()
	var observed []ResponseDeliveryResult
	service.WithResultObserver(func(_ ResponseDeliveryRequest, result ResponseDeliveryResult) {
		observed = append(observed, result)
	})
	result, err := service.Deliver(context.Background(), streamingRequest(), nil)
	if err != nil {
		t.Fatalf("deliver streaming: %v", err)
	}
	if result.Provider != "breeze" || !result.Streaming || !result.AudioDelivered {
		t.Fatalf("streaming result metadata missing: %+v", result)
	}
	if result.ChunkCount != 3 || result.SegmentCount != 2 || result.LipsyncFrames != 6 || result.TotalBytes != 8 {
		t.Fatalf("streaming metrics = %+v", result)
	}
	if len(observed) != 1 || observed[0].ChunkCount != 3 || observed[0].Provider != "breeze" || !observed[0].Streaming {
		t.Fatalf("result observer = %+v", observed)
	}
	if sink.chunks[1].StartMs != 40 {
		t.Fatalf("startMs metadata not propagated: %+v", sink.chunks[1])
	}
}

func TestResponseDeliveryStreamingFallbackReasonsKeepTextOnly(t *testing.T) {
	cases := []struct {
		name       string
		synth      *streamingSynthStub
		reason     string
		wantFailed bool
	}{
		{
			name:       "missing tts configuration",
			synth:      nil,
			reason:     "tts unavailable",
			wantFailed: false,
		},
		{
			name:       "breeze error before first chunk",
			synth:      &streamingSynthStub{err: errors.New("tts stream error 503: upstream unavailable")},
			reason:     "tts stream error 503: upstream unavailable",
			wantFailed: true,
		},
		{
			name:       "empty audio stream",
			synth:      &streamingSynthStub{chunks: []SynthesizedSpeechChunk{{SegmentIndex: 0, FinalChunk: true}}},
			reason:     "empty audio",
			wantFailed: true,
		},
		{
			name:       "stream error chunk before audio",
			synth:      &streamingSynthStub{chunks: []SynthesizedSpeechChunk{{SegmentIndex: 0, Err: "tts stream returned no audio"}}},
			reason:     "tts stream returned no audio",
			wantFailed: true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			sink := &streamingSinkStub{}
			tracker := newResponseTrackerStub()
			var audioSynth ResponseAudioSynthesizer
			if testCase.synth != nil {
				audioSynth = testCase.synth
			}
			service := NewResponseDeliveryService(sink, audioSynth, tracker, nil)
			service.EnableStreaming()
			var observed []ResponseDeliveryResult
			service.WithResultObserver(func(_ ResponseDeliveryRequest, result ResponseDeliveryResult) {
				observed = append(observed, result)
			})
			result, err := service.Deliver(context.Background(), streamingRequest(), nil)
			if err != nil {
				t.Fatalf("fallback should still deliver text: %v", err)
			}
			if len(sink.replies) != 1 || sink.replies[0].Text != "球进了！这脚真漂亮。" {
				t.Fatalf("text was not delivered as fallback: %+v", sink.replies)
			}
			if result.AudioDelivered || len(sink.starts) != 0 || len(sink.chunks) != 0 || len(sink.ends) != 0 || len(sink.audio) != 0 {
				t.Fatalf("fallback emitted audio: result=%+v starts=%d chunks=%d ends=%d legacy=%d", result, len(sink.starts), len(sink.chunks), len(sink.ends), len(sink.audio))
			}
			if result.FallbackReason != testCase.reason || result.FallbackFailed != testCase.wantFailed {
				t.Fatalf("fallback result = %+v, want reason %q failed=%v", result, testCase.reason, testCase.wantFailed)
			}
			if len(sink.statuses) == 0 || sink.statuses[0].State != "tts_fallback" || sink.statuses[0].Reason != testCase.reason {
				t.Fatalf("voice_status fallback reason missing: %+v", sink.statuses)
			}
			if testCase.synth != nil && len(observed) != 1 {
				t.Fatalf("observer calls = %d, want 1", len(observed))
			}
			if len(observed) == 1 && (observed[0].FallbackReason != testCase.reason || observed[0].FallbackFailed != testCase.wantFailed) {
				t.Fatalf("observed fallback = %+v", observed[0])
			}
		})
	}
}

func streamingRequest() ResponseDeliveryRequest {
	request := responseRequest()
	request.Reply = "球进了！这脚真漂亮。"
	return request
}

func TestResponseDeliveryStreamingPathDeliversOrderedChunksOnce(t *testing.T) {
	sink := &streamingSinkStub{}
	synth := &streamingSynthStub{chunks: []SynthesizedSpeechChunk{
		{SegmentIndex: 0, ChunkIndex: 0, Audio: []byte{1, 0}, Lipsync: &SpeechTimeline{FrameMS: 20, Frames: []uint8{50}, DurationMS: 20}},
		{SegmentIndex: 0, ChunkIndex: 1, FinalChunk: true, Audio: []byte{2, 0}},
		{SegmentIndex: 1, ChunkIndex: 0, FinalChunk: true, Audio: []byte{3, 0}},
	}}
	tracker := newResponseTrackerStub()
	var media []MediaDeliveryEvent
	service := NewResponseDeliveryService(sink, synth, tracker, MediaDeliveryRecorderFunc(func(_ context.Context, event MediaDeliveryEvent) error {
		media = append(media, event)
		return nil
	}))
	service.EnableStreaming()
	played := 0
	result, err := service.Deliver(context.Background(), streamingRequest(), func(string) { played++ })
	if err != nil {
		t.Fatalf("deliver streaming: %v", err)
	}
	if !result.AudioDelivered || played != 1 {
		t.Fatalf("result=%+v played=%d", result, played)
	}
	if len(sink.starts) != 1 || sink.starts[0].SampleRate != 24000 || sink.starts[0].Encoding != "pcm16le" {
		t.Fatalf("starts=%+v", sink.starts)
	}
	if len(sink.chunks) != 3 || len(sink.ends) != 1 || sink.ends[0].TotalBytes != 6 || sink.ends[0].Segments != 2 {
		t.Fatalf("chunks=%+v ends=%+v", sink.chunks, sink.ends)
	}
	if sink.chunks[0].Lipsync == nil || sink.chunks[0].SegmentIndex != 0 || !sink.chunks[1].FinalChunk || sink.chunks[2].SegmentIndex != 1 {
		t.Fatalf("chunk metadata lost: %+v", sink.chunks)
	}
	if len(sink.audio) != 0 {
		t.Fatalf("streaming path should not call legacy DeliverAudio: %+v", sink.audio)
	}
	states := map[string]int{}
	for _, event := range media {
		states[event.DeliveryState]++
	}
	if states["audio_started"] != 1 || states["audio_stream_completed"] != 1 {
		t.Fatalf("media states = %+v", states)
	}
	if record, ok := tracker.Lookup("trace-1"); !ok || record.State != DeliveryAudioStarted {
		t.Fatalf("delivery record = %+v ok=%v", record, ok)
	}
	duplicate, err := service.Deliver(context.Background(), streamingRequest(), func(string) { played++ })
	if err != nil || !duplicate.Duplicate || len(sink.starts) != 1 || played != 1 {
		t.Fatalf("duplicate streaming delivery was not suppressed: %+v err=%v starts=%d", duplicate, err, len(sink.starts))
	}
}

func TestResponseDeliveryStreamingFailureBeforeAudioFallsBackToText(t *testing.T) {
	sink := &streamingSinkStub{}
	synth := &streamingSynthStub{err: errors.New("breeze unavailable")}
	tracker := newResponseTrackerStub()
	service := NewResponseDeliveryService(sink, synth, tracker, nil)
	service.EnableStreaming()
	result, err := service.Deliver(context.Background(), streamingRequest(), func(string) {})
	if err != nil {
		t.Fatalf("fallback should not fail delivery: %v", err)
	}
	if result.AudioDelivered || result.FallbackReason == "" || len(sink.replies) != 1 || len(sink.statuses) == 0 {
		t.Fatalf("result=%+v replies=%d statuses=%+v", result, len(sink.replies), sink.statuses)
	}
	if sink.statuses[0].State != "tts_fallback" {
		t.Fatalf("statuses=%+v", sink.statuses)
	}
}

func TestResponseDeliveryStreamingMidStreamErrorMarksFailed(t *testing.T) {
	sink := &streamingSinkStub{}
	synth := &streamingSynthStub{chunks: []SynthesizedSpeechChunk{
		{SegmentIndex: 0, ChunkIndex: 0, Audio: []byte{1, 0}},
		{SegmentIndex: 0, Err: "stream interrupted"},
	}}
	tracker := newResponseTrackerStub()
	service := NewResponseDeliveryService(sink, synth, tracker, nil)
	service.EnableStreaming()
	result, err := service.Deliver(context.Background(), streamingRequest(), func(string) {})
	if err == nil {
		t.Fatal("expected mid-stream error")
	}
	if result.AudioDelivered || len(sink.starts) != 1 || len(sink.ends) != 0 {
		t.Fatalf("result=%+v starts=%d ends=%d", result, len(sink.starts), len(sink.ends))
	}
	if record, ok := tracker.Lookup("trace-1"); !ok || record.State != DeliveryFailed {
		t.Fatalf("record=%+v ok=%v", record, ok)
	}
	_ = time.Second
}

var _ ResponseDeliveryTracker = (*responseTrackerStub)(nil)
var _ StreamingResponseSink = (*streamingSinkStub)(nil)
var _ StreamingResponseSynthesizer = (*streamingSynthStub)(nil)
var _ = companion.Trace{}
