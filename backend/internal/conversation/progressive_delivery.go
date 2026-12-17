package conversation

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"qiuqiu/internal/tts"
)

// CanStreamProgressively reports whether the service can deliver validated
// sentences incrementally (text revisions + ordered streaming audio).
func (service *ResponseDeliveryService) CanStreamProgressively() bool {
	if service == nil || service.sink == nil || service.tracker == nil || !service.streamingActive() {
		return false
	}
	_, ok := service.sink.(StreamingResponseSink)
	return ok
}

type progressiveJob struct {
	baseSegment int
	stream      <-chan SynthesizedSpeechChunk
}

// ProgressiveReplySession coordinates text revisions and streaming TTS for a
// realizer turn whose sentences pass incremental validation.
type ProgressiveReplySession struct {
	service        *ResponseDeliveryService
	request        ResponseDeliveryRequest
	playback       Playback
	streamingSink  StreamingResponseSink
	streamingSynth StreamingResponseSynthesizer
	streamCtx      context.Context
	cancelStream   context.CancelFunc

	jobs       chan progressiveJob
	pumpDone   chan struct{}
	result     ResponseDeliveryResult
	startedAt  time.Time
	suppressed bool

	mu            sync.Mutex
	audioErr      string
	revision      int
	nextSegment   int
	audioStarted  bool
	totalBytes    int
	chunkCount    int
	lipsyncFrames int
	segments      map[int]struct{}
	finished      bool
}

// StartProgressive begins a progressive reply session. Callers should only
// invoke it when CanStreamProgressively is true. If the delivery is a
// duplicate, the returned session is marked Suppressed and emits nothing.
func (service *ResponseDeliveryService) StartProgressive(ctx context.Context, request ResponseDeliveryRequest, playback Playback) (*ProgressiveReplySession, error) {
	if service == nil || !service.CanStreamProgressively() {
		return nil, errors.New("progressive streaming delivery is not configured")
	}
	if request.Trace.ID == "" || request.Trace.UserID == "" || request.Trace.MatchID == "" {
		return nil, errors.New("response delivery request is incomplete")
	}
	if request.TTL <= 0 {
		request.TTL = 30 * time.Second
	}
	if request.DeliveryKey == "" {
		request.DeliveryKey = request.Trace.ID
	}
	if ctx == nil {
		ctx = context.Background()
	}
	streamingSink, _ := service.sink.(StreamingResponseSink)
	streamingSynth, _ := service.synthesizer.(StreamingResponseSynthesizer)
	session := &ProgressiveReplySession{
		service: service, request: request, playback: playback,
		streamingSink: streamingSink, streamingSynth: streamingSynth,
		jobs: make(chan progressiveJob, 32), pumpDone: make(chan struct{}),
		startedAt: time.Now(), segments: map[int]struct{}{},
	}
	if service.synthesizer != nil {
		session.result.Provider = "breeze"
	}
	session.result.Streaming = true
	session.streamCtx, session.cancelStream = context.WithCancel(ctx)
	go session.pump()
	return session, nil
}

// HasRevisions reports whether any text revision was emitted.
func (session *ProgressiveReplySession) HasRevisions() bool {
	return session != nil && session.revision > 0
}

func (session *ProgressiveReplySession) Suppressed() bool {
	return session == nil || session.suppressed
}

func (session *ProgressiveReplySession) ensurePlannedLocked() error {
	service := session.service
	if existing, ok := service.tracker.LookupByDeliveryKey(session.request.DeliveryKey); ok && existing.TraceID != session.request.Trace.ID {
		session.suppressed = true
		return nil
	}
	record, exists := service.tracker.Lookup(session.request.Trace.ID)
	if exists && (isTerminalDeliveryState(record.State) || record.State == DeliveryAudioStarted) {
		session.suppressed = true
		return nil
	}
	if !exists {
		if err := service.tracker.TrackWithPolicy(session.request.Trace, session.request.Trace.UserID, session.request.Trace.MatchID, session.request.DeliveryKey, session.request.Critical, session.request.TTL); err != nil {
			if existing, ok := service.tracker.LookupByDeliveryKey(session.request.DeliveryKey); ok && existing.TraceID != session.request.Trace.ID {
				session.suppressed = true
				return nil
			}
			return fmt.Errorf("plan response delivery: %w", err)
		}
	}
	return nil
}

// AddSentence sends a streaming text revision for a validated sentence and
// starts its TTS stream. Revision numbering is owned by the session.
func (session *ProgressiveReplySession) AddSentence(ctx context.Context, sentence string, cumulative string) error {
	if session == nil || session.Suppressed() || sentence == "" {
		return nil
	}
	service := session.service
	service.mu.Lock()
	if session.suppressed {
		service.mu.Unlock()
		return nil
	}
	if err := session.ensurePlannedLocked(); err != nil {
		service.mu.Unlock()
		return err
	}
	if session.suppressed {
		service.mu.Unlock()
		return nil
	}
	session.revision++
	revision := session.revision
	if err := service.sink.DeliverReply(ctx, ReplyDelivery{
		Text: cumulative, TraceID: session.request.Trace.ID, Source: session.request.Source,
		EventID: session.request.EventID, DeliveryKey: session.request.DeliveryKey,
		Presentation: session.request.Presentation, Streaming: true, Revision: revision,
	}); err != nil {
		_ = service.tracker.Transition(session.request.Trace.ID, DeliveryFailed, service.timestamp())
		service.mu.Unlock()
		return fmt.Errorf("deliver streaming reply revision: %w", err)
	}
	if record, ok := service.tracker.Lookup(session.request.Trace.ID); ok && record.State == DeliveryPlanned {
		if err := service.tracker.Transition(session.request.Trace.ID, DeliveryTextDelivered, service.timestamp()); err != nil {
			service.mu.Unlock()
			return fmt.Errorf("record response text delivery: %w", err)
		}
	}
	session.result.TextDelivered = true
	service.mu.Unlock()

	session.mu.Lock()
	audioFailed := session.audioErr != ""
	session.mu.Unlock()
	if audioFailed || session.streamingSynth == nil {
		return nil
	}
	segmentCount := len(tts.SplitReply(sentence))
	if segmentCount == 0 {
		return nil
	}
	baseSegment := session.nextSegment
	session.nextSegment += segmentCount
	stream, err := session.streamingSynth.StreamResponse(session.streamCtx, sentence, session.request.Presentation)
	if err != nil {
		session.setAudioError(err.Error())
		return nil
	}
	select {
	case session.jobs <- progressiveJob{baseSegment: baseSegment, stream: stream}:
	case <-session.streamCtx.Done():
	}
	return nil
}

func (session *ProgressiveReplySession) setAudioError(reason string) {
	session.mu.Lock()
	if session.audioErr == "" {
		session.audioErr = reason
	}
	session.mu.Unlock()
	session.cancelStream()
}

func (session *ProgressiveReplySession) pump() {
	defer close(session.pumpDone)
	for {
		select {
		case <-session.streamCtx.Done():
			return
		case job, ok := <-session.jobs:
			if !ok {
				return
			}
			for chunk := range job.stream {
				if chunk.Err != "" {
					session.setAudioError(chunk.Err)
					return
				}
				if len(chunk.Audio) == 0 {
					continue
				}
				if session.streamCtx.Err() != nil {
					return
				}
				if err := session.writeChunk(chunk, job.baseSegment); err != nil {
					session.setAudioError(err.Error())
					return
				}
			}
			if session.streamCtx.Err() != nil {
				return
			}
		}
	}
}

func (session *ProgressiveReplySession) writeChunk(chunk SynthesizedSpeechChunk, baseSegment int) error {
	service := session.service
	if !session.audioStarted {
		service.mu.Lock()
		record, ok := service.tracker.Lookup(session.request.Trace.ID)
		if !ok {
			service.mu.Unlock()
			return errors.New("delivery record missing for streaming audio")
		}
		if record.State == DeliveryTextDelivered || record.State == DeliveryPlanned {
			if err := service.tracker.Transition(session.request.Trace.ID, DeliveryAudioStarted, service.timestamp()); err != nil {
				service.mu.Unlock()
				return fmt.Errorf("record response audio start: %w", err)
			}
		} else if record.State != DeliveryAudioStarted {
			service.mu.Unlock()
			return fmt.Errorf("delivery state %q cannot start audio", record.State)
		}
		if err := session.streamingSink.DeliverStreamStart(session.streamCtx, StreamStart{
			TraceID: session.request.Trace.ID, DeliveryKey: session.request.DeliveryKey,
			MIME: "audio/pcm;rate=24000;format=s16le", SampleRate: 24000, Channels: 1, Encoding: "pcm16le",
			Source: session.request.Source, EventID: session.request.EventID,
		}); err != nil {
			_ = service.tracker.Transition(session.request.Trace.ID, DeliveryFailed, service.timestamp())
			service.mu.Unlock()
			return fmt.Errorf("deliver response audio start: %w", err)
		}
		service.mu.Unlock()
		session.audioStarted = true
		session.result.FirstChunkLatencyMS = time.Since(session.startedAt).Milliseconds()
		if session.playback != nil {
			session.playback(session.request.Trace.ID)
		}
		if err := service.recordMedia(session.streamCtx, session.request, "audio/pcm;rate=24000", "audio_started", ""); err != nil {
			return err
		}
	}
	mapped := chunk
	mapped.SegmentIndex = baseSegment + chunk.SegmentIndex
	if err := session.streamingSink.DeliverStreamChunk(session.streamCtx, StreamChunkDelivery{
		TraceID: session.request.Trace.ID, DeliveryKey: session.request.DeliveryKey,
		SegmentIndex: mapped.SegmentIndex, ChunkIndex: mapped.ChunkIndex, StartMs: mapped.StartMs,
		FinalChunk: mapped.FinalChunk, Audio: mapped.Audio, Lipsync: mapped.Lipsync,
	}); err != nil {
		return fmt.Errorf("deliver response audio chunk: %w", err)
	}
	session.totalBytes += len(chunk.Audio)
	session.chunkCount++
	session.segments[mapped.SegmentIndex] = struct{}{}
	if chunk.Lipsync != nil {
		session.lipsyncFrames += len(chunk.Lipsync.Frames)
	}
	return nil
}

func (session *ProgressiveReplySession) closeJobs() {
	session.mu.Lock()
	if session.finished {
		session.mu.Unlock()
		return
	}
	session.finished = true
	session.mu.Unlock()
	close(session.jobs)
}

// Complete delivers the final authoritative text revision, waits for audio to
// finish and closes the voice stream. Earlier audio problems degrade to text.
func (session *ProgressiveReplySession) Complete(ctx context.Context, finalText string) (ResponseDeliveryResult, error) {
	if session == nil {
		return ResponseDeliveryResult{}, nil
	}
	if session.suppressed {
		session.cancelStream()
		session.closeJobs()
		<-session.pumpDone
		session.result.Duplicate = true
		return session.result, nil
	}
	session.service.mu.Lock()
	session.revision++
	revision := session.revision
	if err := session.service.sink.DeliverReply(ctx, ReplyDelivery{
		Text: finalText, TraceID: session.request.Trace.ID, Source: session.request.Source,
		EventID: session.request.EventID, DeliveryKey: session.request.DeliveryKey,
		Presentation: session.request.Presentation, Streaming: true, Revision: revision, Final: true,
	}); err != nil {
		session.service.mu.Unlock()
		session.cancelStream()
		session.closeJobs()
		<-session.pumpDone
		return session.result, fmt.Errorf("deliver final reply revision: %w", err)
	}
	session.service.mu.Unlock()
	session.closeJobs()
	<-session.pumpDone

	session.mu.Lock()
	audioErr := session.audioErr
	session.mu.Unlock()
	service := session.service
	result := session.result
	result.ChunkCount = session.chunkCount
	result.SegmentCount = len(session.segments)
	result.LipsyncFrames = session.lipsyncFrames
	result.TotalBytes = session.totalBytes
	result.Streaming = true

	service.mu.Lock()
	defer service.mu.Unlock()
	if audioErr != "" {
		result.FallbackReason = audioErr
		result.FallbackFailed = true
		_ = service.sink.DeliverStatus(ctx, DeliveryStatus{Kind: "voice", State: "tts_fallback", Reason: audioErr, TraceID: session.request.Trace.ID})
		_ = service.recordMedia(ctx, session.request, "audio/pcm;rate=24000", "failed", audioErr)
		if session.audioStarted {
			_ = session.streamingSink.DeliverStreamEnd(ctx, StreamEnd{
				TraceID: session.request.Trace.ID, DeliveryKey: session.request.DeliveryKey,
				Segments: len(session.segments), TotalBytes: session.totalBytes, Status: "failed",
			})
			_ = service.tracker.Transition(session.request.Trace.ID, DeliveryFailed, service.timestamp())
			return result, fmt.Errorf("stream response audio: %s", audioErr)
		}
		if !session.request.Critical {
			_ = service.tracker.Transition(session.request.Trace.ID, DeliveryCompleted, service.timestamp())
		}
		return result, nil
	}
	if !session.audioStarted {
		reason := "empty audio"
		failed := true
		if session.streamingSynth == nil {
			reason = "tts unavailable"
			failed = false
		}
		result.FallbackReason = reason
		result.FallbackFailed = failed
		_ = service.sink.DeliverStatus(ctx, DeliveryStatus{Kind: "voice", State: "tts_fallback", Reason: reason, TraceID: session.request.Trace.ID})
		mediaState := "skipped"
		if failed {
			mediaState = "failed"
		}
		_ = service.recordMedia(ctx, session.request, "", mediaState, reason)
		if !session.request.Critical {
			_ = service.tracker.Transition(session.request.Trace.ID, DeliveryCompleted, service.timestamp())
		}
		return result, nil
	}
	if err := session.streamingSink.DeliverStreamEnd(ctx, StreamEnd{
		TraceID: session.request.Trace.ID, DeliveryKey: session.request.DeliveryKey,
		Segments: len(session.segments), TotalBytes: session.totalBytes, Status: "completed",
	}); err != nil {
		_ = service.tracker.Transition(session.request.Trace.ID, DeliveryFailed, service.timestamp())
		_ = service.recordMedia(ctx, session.request, "audio/pcm;rate=24000", "failed", err.Error())
		return result, fmt.Errorf("deliver response audio end: %w", err)
	}
	result.AudioDelivered = true
	_ = service.recordMedia(ctx, session.request, "audio/pcm;rate=24000", "audio_stream_completed", fmt.Sprintf("segments=%d chunks=%d bytes=%d", result.SegmentCount, result.ChunkCount, result.TotalBytes))
	return result, nil
}

// FailAfterRelease stops TTS, delivers the final fallback text revision and
// closes the stream. Earlier audio may already have played and is not replayed.
func (session *ProgressiveReplySession) FailAfterRelease(ctx context.Context, fallbackText string, rule string) (ResponseDeliveryResult, error) {
	if session == nil {
		return ResponseDeliveryResult{}, nil
	}
	session.cancelStream()
	session.closeJobs()
	<-session.pumpDone
	if session.suppressed {
		session.result.Duplicate = true
		return session.result, nil
	}
	service := session.service
	result := session.result
	result.ChunkCount = session.chunkCount
	result.SegmentCount = len(session.segments)
	result.LipsyncFrames = session.lipsyncFrames
	result.TotalBytes = session.totalBytes
	result.Streaming = true
	result.FallbackReason = rule
	result.FallbackFailed = true

	service.mu.Lock()
	defer service.mu.Unlock()
	session.revision++
	if err := service.sink.DeliverReply(ctx, ReplyDelivery{
		Text: fallbackText, TraceID: session.request.Trace.ID, Source: session.request.Source,
		EventID: session.request.EventID, DeliveryKey: session.request.DeliveryKey,
		Presentation: session.request.Presentation, Streaming: true, Revision: session.revision, Final: true, Fallback: true,
	}); err != nil {
		return result, fmt.Errorf("deliver fallback reply revision: %w", err)
	}
	reason := "stream_validation:" + rule
	if session.audioStarted {
		_ = session.streamingSink.DeliverStreamEnd(ctx, StreamEnd{
			TraceID: session.request.Trace.ID, DeliveryKey: session.request.DeliveryKey,
			Segments: len(session.segments), TotalBytes: session.totalBytes, Status: "fallback", Reason: rule,
		})
		_ = service.recordMedia(ctx, session.request, "audio/pcm;rate=24000", "failed", reason)
		_ = service.tracker.Transition(session.request.Trace.ID, DeliveryFailed, service.timestamp())
	} else {
		_ = service.sink.DeliverStatus(ctx, DeliveryStatus{Kind: "voice", State: "tts_fallback", Reason: rule, TraceID: session.request.Trace.ID})
		_ = service.recordMedia(ctx, session.request, "", "failed", reason)
		if !session.request.Critical {
			_ = service.tracker.Transition(session.request.Trace.ID, DeliveryCompleted, service.timestamp())
		}
	}
	return result, nil
}

// Discard releases a session that never emitted revisions so the caller can
// fall back to the standard delivery path.
func (session *ProgressiveReplySession) Discard() {
	if session == nil {
		return
	}
	session.cancelStream()
	session.closeJobs()
	<-session.pumpDone
}

