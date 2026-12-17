package conversation

import (
	"context"
	"fmt"
	"time"

	"qiuqiu/internal/relationship"
)

type SpeechTimeline struct {
	FrameMS    int     `json:"frameMs"`
	Frames     []uint8 `json:"frames"`
	DurationMS int     `json:"durationMs"`
}

type StreamStart struct {
	TraceID     string
	DeliveryKey string
	MIME        string
	SampleRate  int
	Channels    int
	Encoding    string
	Source      string
	EventID     string
}

type StreamChunkDelivery struct {
	TraceID      string
	DeliveryKey  string
	SegmentIndex int
	ChunkIndex   int
	StartMs      int
	FinalChunk   bool
	Audio        []byte
	Lipsync      *SpeechTimeline
}

type StreamEnd struct {
	TraceID     string
	DeliveryKey string
	Segments    int
	TotalBytes  int
	Status      string
	Reason      string
}

type SynthesizedSpeechChunk struct {
	SegmentIndex int
	ChunkIndex   int
	StartMs      int
	FinalChunk   bool
	Audio        []byte
	Lipsync      *SpeechTimeline
	Err          string
}

type StreamingResponseSynthesizer interface {
	StreamResponse(ctx context.Context, text string, presentation relationship.PresentationPlan) (<-chan SynthesizedSpeechChunk, error)
}

type StreamingResponseSink interface {
	DeliverStreamStart(context.Context, StreamStart) error
	DeliverStreamChunk(context.Context, StreamChunkDelivery) error
	DeliverStreamEnd(context.Context, StreamEnd) error
}

// EnableStreaming opts the delivery service into the streaming TTS path when
// both the sink and synthesizer support streaming interfaces.
func (service *ResponseDeliveryService) EnableStreaming() {
	if service == nil {
		return
	}
	service.mu.Lock()
	service.streamingEnabled = true
	service.mu.Unlock()
}

func (service *ResponseDeliveryService) streamingActive() bool {
	service.mu.Lock()
	defer service.mu.Unlock()
	return service.streamingEnabled
}

func (service *ResponseDeliveryService) deliverStreaming(
	ctx context.Context,
	request ResponseDeliveryRequest,
	result ResponseDeliveryResult,
	playback Playback,
	sink StreamingResponseSink,
	synthesizer StreamingResponseSynthesizer,
) (ResponseDeliveryResult, error) {
	result.Streaming = true
	startedAt := time.Now()
	chunks, err := synthesizer.StreamResponse(ctx, request.Reply, request.Presentation)
	if err != nil {
		if ctx.Err() != nil {
			service.interrupt(request.Trace.ID)
			return result, ctx.Err()
		}
		return service.completeWithFallback(ctx, request, result, err.Error(), err)
	}
	started := false
	totalBytes := 0
	segmentSet := map[int]bool{}
	chunkCount := 0
	lipsyncFrames := 0
	for chunk := range chunks {
		if chunk.Err != "" {
			if ctx.Err() != nil {
				service.interrupt(request.Trace.ID)
				return result, ctx.Err()
			}
			if !started {
				return service.completeWithFallback(ctx, request, result, chunk.Err, fmt.Errorf("%s", chunk.Err))
			}
			_ = service.tracker.Transition(request.Trace.ID, DeliveryFailed, service.timestamp())
			_ = service.recordMedia(ctx, request, "audio/pcm;rate=24000", "failed", chunk.Err)
			return result, fmt.Errorf("stream response audio: %s", chunk.Err)
		}
		if ctx.Err() != nil {
			service.interrupt(request.Trace.ID)
			return result, ctx.Err()
		}
		if len(chunk.Audio) == 0 {
			continue
		}
		if !started {
			service.mu.Lock()
			if current, ok := service.tracker.Lookup(request.Trace.ID); ok && (isTerminalDeliveryState(current.State) || current.State == DeliveryAudioStarted) {
				service.mu.Unlock()
				result.Duplicate = true
				return result, nil
			}
			if err := service.tracker.Transition(request.Trace.ID, DeliveryAudioStarted, service.timestamp()); err != nil {
				service.mu.Unlock()
				return result, fmt.Errorf("record response audio start: %w", err)
			}
			if err := sink.DeliverStreamStart(ctx, StreamStart{
				TraceID: request.Trace.ID, DeliveryKey: request.DeliveryKey,
				MIME: "audio/pcm;rate=24000;format=s16le", SampleRate: 24000, Channels: 1, Encoding: "pcm16le",
				Source: request.Source, EventID: request.EventID,
			}); err != nil {
				_ = service.tracker.Transition(request.Trace.ID, DeliveryFailed, service.timestamp())
				service.mu.Unlock()
				return result, fmt.Errorf("deliver response audio start: %w", err)
			}
			service.mu.Unlock()
			started = true
			result.FirstChunkLatencyMS = time.Since(startedAt).Milliseconds()
			if playback != nil {
				playback(request.Trace.ID)
			}
			if err := service.recordMedia(ctx, request, "audio/pcm;rate=24000", "audio_started", ""); err != nil {
				return result, fmt.Errorf("record response audio delivery: %w", err)
			}
		}
		if err := sink.DeliverStreamChunk(ctx, StreamChunkDelivery{
			TraceID: request.Trace.ID, DeliveryKey: request.DeliveryKey,
			SegmentIndex: chunk.SegmentIndex, ChunkIndex: chunk.ChunkIndex,
			StartMs:    chunk.StartMs,
			FinalChunk: chunk.FinalChunk, Audio: chunk.Audio, Lipsync: chunk.Lipsync,
		}); err != nil {
			_ = service.tracker.Transition(request.Trace.ID, DeliveryFailed, service.timestamp())
			_ = service.recordMedia(ctx, request, "audio/pcm;rate=24000", "failed", err.Error())
			return result, fmt.Errorf("deliver response audio chunk: %w", err)
		}
		totalBytes += len(chunk.Audio)
		chunkCount++
		segmentSet[chunk.SegmentIndex] = true
		if chunk.Lipsync != nil {
			lipsyncFrames += len(chunk.Lipsync.Frames)
		}
	}
	result.TotalBytes = totalBytes
	result.ChunkCount = chunkCount
	result.SegmentCount = len(segmentSet)
	result.LipsyncFrames = lipsyncFrames
	if !started {
		return service.completeWithFallback(ctx, request, result, "empty audio", nil)
	}
	if ctx.Err() != nil {
		service.interrupt(request.Trace.ID)
		return result, ctx.Err()
	}
	if err := sink.DeliverStreamEnd(ctx, StreamEnd{
		TraceID: request.Trace.ID, DeliveryKey: request.DeliveryKey,
		Segments: len(segmentSet), TotalBytes: totalBytes, Status: "completed",
	}); err != nil {
		_ = service.tracker.Transition(request.Trace.ID, DeliveryFailed, service.timestamp())
		_ = service.recordMedia(ctx, request, "audio/pcm;rate=24000", "failed", err.Error())
		return result, fmt.Errorf("deliver response audio end: %w", err)
	}
	result.AudioDelivered = true
	if err := service.recordMedia(ctx, request, "audio/pcm;rate=24000", "audio_stream_completed", fmt.Sprintf("segments=%d chunks=%d bytes=%d", len(segmentSet), chunkCount, totalBytes)); err != nil {
		return result, fmt.Errorf("record response audio completion: %w", err)
	}
	return result, nil
}
