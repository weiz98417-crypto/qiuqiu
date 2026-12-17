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

type progressiveSynthStub struct {
	mu      sync.Mutex
	calls   int
	handler func(call int, ctx context.Context) <-chan SynthesizedSpeechChunk
	err     error
}

func (stub *progressiveSynthStub) SynthesizeResponse(context.Context, string, relationship.PresentationPlan) (SynthesizedAudio, error) {
	return SynthesizedAudio{}, errors.New("unused")
}

func (stub *progressiveSynthStub) StreamResponse(ctx context.Context, text string, _ relationship.PresentationPlan) (<-chan SynthesizedSpeechChunk, error) {
	stub.mu.Lock()
	call := stub.calls
	stub.calls++
	handler := stub.handler
	err := stub.err
	stub.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if handler != nil {
		return handler(call, ctx), nil
	}
	ch := make(chan SynthesizedSpeechChunk, 2)
	ch <- SynthesizedSpeechChunk{
		SegmentIndex: 0, ChunkIndex: 0, Audio: []byte{byte(call + 1), 0},
		Lipsync: &SpeechTimeline{FrameMS: 20, Frames: []uint8{10, 20}, DurationMS: 40},
	}
	ch <- SynthesizedSpeechChunk{
		SegmentIndex: 0, ChunkIndex: 1, FinalChunk: true, Audio: []byte{2, 0},
		Lipsync: &SpeechTimeline{FrameMS: 20, Frames: []uint8{30}, DurationMS: 20},
	}
	close(ch)
	return ch, nil
}

func progressiveRequest() ResponseDeliveryRequest {
	request := responseRequest()
	request.Reply = ""
	request.Critical = false
	return request
}

func TestProgressiveSessionDeliversRevisionsOrderedAudioAndFinal(t *testing.T) {
	sink := &streamingSinkStub{}
	synth := &progressiveSynthStub{}
	tracker := newResponseTrackerStub()
	var media []MediaDeliveryEvent
	service := NewResponseDeliveryService(sink, synth, tracker, MediaDeliveryRecorderFunc(func(_ context.Context, event MediaDeliveryEvent) error {
		media = append(media, event)
		return nil
	}))
	service.EnableStreaming()
	if !service.CanStreamProgressively() {
		t.Fatal("service should support progressive streaming")
	}
	ctx := context.Background()
	session, err := service.StartProgressive(ctx, progressiveRequest(), nil)
	if err != nil {
		t.Fatalf("StartProgressive: %v", err)
	}
	if err := session.AddSentence(ctx, "第一句。", "第一句。"); err != nil {
		t.Fatalf("AddSentence 1: %v", err)
	}
	if err := session.AddSentence(ctx, "第二句。", "第一句。第二句。"); err != nil {
		t.Fatalf("AddSentence 2: %v", err)
	}
	result, err := session.Complete(ctx, "第一句。第二句。")
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if !result.TextDelivered || !result.AudioDelivered || !result.Streaming || result.ChunkCount != 4 || result.SegmentCount != 2 || result.LipsyncFrames != 6 || result.TotalBytes != 8 {
		t.Fatalf("result = %+v", result)
	}
	if len(sink.replies) != 3 {
		t.Fatalf("replies = %+v", sink.replies)
	}
	if !sink.replies[0].Streaming || sink.replies[0].Revision != 1 || sink.replies[0].Final || sink.replies[0].Text != "第一句。" {
		t.Fatalf("revision 1 = %+v", sink.replies[0])
	}
	if sink.replies[1].Revision != 2 || sink.replies[1].Final || sink.replies[1].Text != "第一句。第二句。" {
		t.Fatalf("revision 2 = %+v", sink.replies[1])
	}
	if sink.replies[2].Revision != 3 || !sink.replies[2].Final || sink.replies[2].Fallback || sink.replies[2].Text != "第一句。第二句。" {
		t.Fatalf("final revision = %+v", sink.replies[2])
	}
	if len(sink.starts) != 1 || len(sink.ends) != 1 || sink.ends[0].Status != "completed" || sink.ends[0].Segments != 2 || sink.ends[0].TotalBytes != 8 {
		t.Fatalf("streams starts=%+v ends=%+v", sink.starts, sink.ends)
	}
	segmentSeen := map[int]bool{}
	for _, chunk := range sink.chunks {
		segmentSeen[chunk.SegmentIndex] = true
	}
	if !segmentSeen[0] || !segmentSeen[1] {
		t.Fatalf("segment indices = %+v", sink.chunks)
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
	if synth.calls != 2 {
		t.Fatalf("tts calls = %d, want 2 sentences", synth.calls)
	}
}

func TestProgressiveSessionSuppressesDuplicateDelivery(t *testing.T) {
	sink := &streamingSinkStub{}
	synth := &progressiveSynthStub{}
	tracker := newResponseTrackerStub()
	service := NewResponseDeliveryService(sink, synth, tracker, nil)
	service.EnableStreaming()
	ctx := context.Background()
	if err := tracker.TrackWithPolicy(companion.Trace{ID: "trace-1"}, "user-1", "match-1", "goal:1", false, time.Minute); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if err := tracker.Transition("trace-1", DeliveryTextDelivered, time.Now().UTC()); err != nil {
		t.Fatalf("transition text: %v", err)
	}
	if err := tracker.Transition("trace-1", DeliveryAudioStarted, time.Now().UTC()); err != nil {
		t.Fatalf("transition audio: %v", err)
	}
	session, err := service.StartProgressive(ctx, progressiveRequest(), nil)
	if err != nil {
		t.Fatalf("StartProgressive: %v", err)
	}
	if err := session.AddSentence(ctx, "第一句。", "第一句。"); err != nil {
		t.Fatalf("AddSentence: %v", err)
	}
	result, err := session.Complete(ctx, "第一句。")
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if !session.Suppressed() || !result.Duplicate || len(sink.replies) != 0 || len(sink.starts) != 0 || len(sink.chunks) != 0 || len(sink.ends) != 0 {
		t.Fatalf("duplicate session emitted output: suppressed=%v result=%+v replies=%d starts=%d", session.Suppressed(), result, len(sink.replies), len(sink.starts))
	}
}

func TestProgressiveSessionTTSFailureDegradesToText(t *testing.T) {
	sink := &streamingSinkStub{}
	synth := &progressiveSynthStub{err: errors.New("tts stream error 502: upstream failed")}
	tracker := newResponseTrackerStub()
	service := NewResponseDeliveryService(sink, synth, tracker, nil)
	service.EnableStreaming()
	ctx := context.Background()
	session, err := service.StartProgressive(ctx, progressiveRequest(), nil)
	if err != nil {
		t.Fatalf("StartProgressive: %v", err)
	}
	if err := session.AddSentence(ctx, "第一句。", "第一句。"); err != nil {
		t.Fatalf("AddSentence: %v", err)
	}
	result, err := session.Complete(ctx, "第一句。")
	if err != nil {
		t.Fatalf("Complete should keep text delivery: %v", err)
	}
	if result.AudioDelivered || result.FallbackReason != "tts stream error 502: upstream failed" || !result.FallbackFailed {
		t.Fatalf("result = %+v", result)
	}
	if len(sink.replies) != 2 || !sink.replies[1].Final || sink.replies[1].Fallback {
		t.Fatalf("replies = %+v", sink.replies)
	}
	if len(sink.starts) != 0 || len(sink.chunks) != 0 || len(sink.statuses) == 0 || sink.statuses[0].State != "tts_fallback" {
		t.Fatalf("starts=%d chunks=%d statuses=%+v", len(sink.starts), len(sink.chunks), sink.statuses)
	}
	if record, ok := tracker.Lookup("trace-1"); !ok || record.State != DeliveryCompleted {
		t.Fatalf("record = %+v ok=%v", record, ok)
	}
}

func TestProgressiveSessionFailAfterReleaseStopsAudioAndReplacesText(t *testing.T) {
	sink := &streamingSinkStub{}
	blocked := make(chan struct{})
	synth := &progressiveSynthStub{handler: func(_ int, ctx context.Context) <-chan SynthesizedSpeechChunk {
		ch := make(chan SynthesizedSpeechChunk, 2)
		ch <- SynthesizedSpeechChunk{
			SegmentIndex: 0, ChunkIndex: 0, Audio: []byte{1, 0},
			Lipsync: &SpeechTimeline{FrameMS: 20, Frames: []uint8{50}, DurationMS: 20},
		}
		go func() {
			defer close(ch)
			select {
			case <-ctx.Done():
			case <-blocked:
			}
		}()
		return ch
	}}
	tracker := newResponseTrackerStub()
	service := NewResponseDeliveryService(sink, synth, tracker, nil)
	service.EnableStreaming()
	ctx := context.Background()
	session, err := service.StartProgressive(ctx, progressiveRequest(), nil)
	if err != nil {
		t.Fatalf("StartProgressive: %v", err)
	}
	if err := session.AddSentence(ctx, "第一句。", "第一句。"); err != nil {
		t.Fatalf("AddSentence: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(sink.chunks) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(sink.chunks) == 0 || len(sink.starts) != 1 {
		t.Fatalf("first chunk did not stream: chunks=%d starts=%d", len(sink.chunks), len(sink.starts))
	}
	result, err := session.FailAfterRelease(ctx, "可靠底稿。", "forbidden_topic")
	if err != nil {
		t.Fatalf("FailAfterRelease: %v", err)
	}
	if result.AudioDelivered || result.FallbackReason != "forbidden_topic" || !result.FallbackFailed {
		t.Fatalf("result = %+v", result)
	}
	lastReply := sink.replies[len(sink.replies)-1]
	if len(sink.replies) != 2 || !lastReply.Final || !lastReply.Fallback || lastReply.Revision != 2 || lastReply.Text != "可靠底稿。" {
		t.Fatalf("final fallback revision = %+v all=%+v", lastReply, sink.replies)
	}
	if len(sink.ends) != 1 || sink.ends[0].Status != "fallback" || sink.ends[0].Reason != "forbidden_topic" {
		t.Fatalf("stream ends = %+v", sink.ends)
	}
	if record, ok := tracker.Lookup("trace-1"); !ok || record.State != DeliveryFailed {
		t.Fatalf("record = %+v ok=%v", record, ok)
	}
	if len(sink.statuses) != 0 {
		t.Fatalf("stream fallback should be carried by voice_stream_end, got statuses=%+v", sink.statuses)
	}
}

func TestProgressiveSessionDiscardEmitsNothing(t *testing.T) {
	sink := &streamingSinkStub{}
	synth := &progressiveSynthStub{}
	tracker := newResponseTrackerStub()
	service := NewResponseDeliveryService(sink, synth, tracker, nil)
	service.EnableStreaming()
	session, err := service.StartProgressive(context.Background(), progressiveRequest(), nil)
	if err != nil {
		t.Fatalf("StartProgressive: %v", err)
	}
	session.Discard()
	if session.HasRevisions() || len(sink.replies) != 0 || len(sink.starts) != 0 {
		t.Fatalf("discarded session emitted output: [%t] replies=%d", session.HasRevisions(), len(sink.replies))
	}
	if _, ok := tracker.Lookup("trace-1"); ok {
		t.Fatal("discarded session should not plan a delivery record")
	}
}
