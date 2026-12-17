package main

import (
	"context"
	"sync"
	"testing"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/conversation"
	"qiuqiu/internal/relationship"
	"qiuqiu/internal/tts"
)

type fakeStreamingSynthesizer struct {
	mu       sync.Mutex
	requests []string
}

func (fake *fakeStreamingSynthesizer) Synthesize(context.Context, string, string) (*tts.SynthesizeResult, error) {
	return &tts.SynthesizeResult{AudioData: []byte("whole-audio"), MimeType: "audio/mpeg"}, nil
}

func (fake *fakeStreamingSynthesizer) SynthesizeWithInstruction(ctx context.Context, text, voiceID, _ string) (*tts.SynthesizeResult, error) {
	return fake.Synthesize(ctx, text, voiceID)
}

func (fake *fakeStreamingSynthesizer) SynthesizeStream(_ context.Context, text, _ string) (<-chan tts.StreamChunk, error) {
	fake.mu.Lock()
	fake.requests = append(fake.requests, text)
	fake.mu.Unlock()
	ch := make(chan tts.StreamChunk, 3)
	go func() {
		defer close(ch)
		ch <- tts.StreamChunk{Audio: []byte{1, 0, 2, 0, 3, 0, 4, 0}, WordTimestamps: []tts.WordTimestamp{{Index: 0, Word: text, Start: 0, End: 0.2}}}
		ch <- tts.StreamChunk{Audio: []byte{5, 0, 6, 0}}
		ch <- tts.StreamChunk{Done: true}
	}()
	return ch, nil
}

func TestStreamResponseSplitsSegmentsKeepsOrderAndMarksFinalChunks(t *testing.T) {
	fake := &fakeStreamingSynthesizer{}
	adapter := responseSpeechSynthesizer{synthesizer: fake}
	stream, err := adapter.StreamResponse(context.Background(), "球进了！这脚传球真的很漂亮，完全把防线拉开了。", relationship.PresentationPlan{})
	if err != nil {
		t.Fatalf("StreamResponse: %v", err)
	}
	type chunkSummary struct {
		segment    int
		chunkIndex int
		final      bool
		audioBytes int
		hasLipsync bool
	}
	var summaries []chunkSummary
	for chunk := range stream {
		if chunk.Err != "" {
			t.Fatalf("stream chunk error: %s", chunk.Err)
		}
		summaries = append(summaries, chunkSummary{chunk.SegmentIndex, chunk.ChunkIndex, chunk.FinalChunk, len(chunk.Audio), chunk.Lipsync != nil && len(chunk.Lipsync.Frames) > 0})
	}
	if len(summaries) != 6 {
		t.Fatalf("got %d chunks, want 2 chunks x 3 segments: %+v", len(summaries), summaries)
	}
	lastSegment := -1
	finalBySegment := map[int]bool{}
	chunkCount := map[int]int{}
	for _, summary := range summaries {
		if summary.segment < lastSegment {
			t.Fatalf("segments arrived out of order: %+v", summaries)
		}
		lastSegment = summary.segment
		if summary.audioBytes == 0 || !summary.hasLipsync {
			t.Fatalf("chunk missing audio or lipsync: %+v", summary)
		}
		chunkCount[summary.segment]++
		if summary.final {
			finalBySegment[summary.segment] = true
		}
	}
	for segment, count := range chunkCount {
		if count != 2 || !finalBySegment[segment] {
			t.Fatalf("segment %d chunks=%d final=%v", segment, count, finalBySegment[segment])
		}
	}
	if len(fake.requests) != 3 {
		t.Fatalf("tts stream requests = %d, want 3 segments: %v", len(fake.requests), fake.requests)
	}
}

type oversizedChunkSynthesizer struct{}

func (oversizedChunkSynthesizer) Synthesize(context.Context, string, string) (*tts.SynthesizeResult, error) {
	return &tts.SynthesizeResult{AudioData: []byte("whole"), MimeType: "audio/mpeg"}, nil
}

func (s oversizedChunkSynthesizer) SynthesizeWithInstruction(ctx context.Context, text, voiceID, _ string) (*tts.SynthesizeResult, error) {
	return s.Synthesize(ctx, text, voiceID)
}

func (s oversizedChunkSynthesizer) SynthesizeStream(_ context.Context, text, _ string) (<-chan tts.StreamChunk, error) {
	ch := make(chan tts.StreamChunk, 2)
	go func() {
		defer close(ch)
		// 2.5 seconds of 24kHz PCM16LE in one Breeze row.
		audio := make([]byte, maxStreamAudioChunkBytes*2+maxStreamAudioChunkBytes/2)
		for index := 0; index < len(audio); index += 2 {
			audio[index] = byte(index % 251)
			audio[index+1] = byte(index % 241)
		}
		ch <- tts.StreamChunk{Audio: audio, WordTimestamps: []tts.WordTimestamp{{Index: 0, Word: text, Start: 0, End: 2.5}}}
		ch <- tts.StreamChunk{Done: true}
	}()
	return ch, nil
}

func TestStreamResponseCapsChunkSizeAndTracksSegmentStartMs(t *testing.T) {
	adapter := responseSpeechSynthesizer{synthesizer: oversizedChunkSynthesizer{}}
	stream, err := adapter.StreamResponse(context.Background(), "球进了！", relationship.PresentationPlan{})
	if err != nil {
		t.Fatalf("StreamResponse: %v", err)
	}
	var chunks []conversation.SynthesizedSpeechChunk
	for chunk := range stream {
		if chunk.Err != "" {
			t.Fatalf("stream chunk error: %s", chunk.Err)
		}
		chunks = append(chunks, chunk)
	}
	if len(chunks) != 3 {
		t.Fatalf("chunks = %d, want 3 capped chunks", len(chunks))
	}
	expectedBytes := maxStreamAudioChunkBytes*2 + maxStreamAudioChunkBytes/2
	total := 0
	for index, chunk := range chunks {
		if len(chunk.Audio) > maxStreamAudioChunkBytes {
			t.Fatalf("chunk %d audio bytes = %d, exceeds cap %d", index, len(chunk.Audio), maxStreamAudioChunkBytes)
		}
		total += len(chunk.Audio)
		wantStart := index * 1000
		if chunk.StartMs != wantStart {
			t.Fatalf("chunk %d startMs = %d, want %d", index, chunk.StartMs, wantStart)
		}
		if chunk.ChunkIndex != index {
			t.Fatalf("chunk %d chunkIndex = %d", index, chunk.ChunkIndex)
		}
		if chunk.FinalChunk != (index == len(chunks)-1) {
			t.Fatalf("chunk %d finalChunk = %v", index, chunk.FinalChunk)
		}
		if chunk.Lipsync == nil || len(chunk.Lipsync.Frames) == 0 || len(chunk.Lipsync.Frames) > 51 {
			t.Fatalf("chunk %d lipsync frames = %+v", index, chunk.Lipsync)
		}
	}
	if total != expectedBytes {
		t.Fatalf("total audio bytes = %d, want %d", total, expectedBytes)
	}
}

func TestApplyVoiceDeliveryResultRecordsFallbackAndStreamingMetrics(t *testing.T) {
	trace := companion.Trace{ID: "trace-voice-meta"}
	applyVoiceDeliveryResult(&trace, conversation.ResponseDeliveryResult{
		Provider: "breeze", Streaming: false, FallbackReason: "tts unavailable",
	})
	if trace.Voice == nil || trace.Voice.TTSProvider != "breeze" || trace.Voice.TTSStatus != "skipped" || trace.Voice.FallbackReason != "tts unavailable" || trace.Voice.TTSError != "" {
		t.Fatalf("missing-key fallback metadata = %+v", trace.Voice)
	}
	failedTrace := companion.Trace{ID: "trace-voice-meta-2"}
	applyVoiceDeliveryResult(&failedTrace, conversation.ResponseDeliveryResult{
		Provider: "breeze", Streaming: true, FallbackReason: "tts stream error 503: upstream unavailable", FallbackFailed: true,
	})
	if failedTrace.Voice == nil || failedTrace.Voice.TTSStatus != "failed" || failedTrace.Voice.FallbackReason == "" || failedTrace.Voice.TTSError == "" || !failedTrace.Voice.TTSStreaming {
		t.Fatalf("provider failure metadata = %+v", failedTrace.Voice)
	}
	okTrace := companion.Trace{ID: "trace-voice-meta-3"}
	applyVoiceDeliveryResult(&okTrace, conversation.ResponseDeliveryResult{
		Provider: "breeze", Streaming: true, AudioDelivered: true, FirstChunkLatencyMS: 120,
		ChunkCount: 4, SegmentCount: 2, LipsyncFrames: 20, TotalBytes: 4096,
	})
	meta := okTrace.Voice
	if meta == nil || meta.TTSStatus != "ok" || meta.FirstChunkLatencyMS != 120 || meta.TTSChunkCount != 4 || meta.TTSSegmentCount != 2 || meta.LipsyncFrames != 20 || meta.TTSByteCount != 4096 || meta.FallbackReason != "" {
		t.Fatalf("streaming success metadata = %+v", meta)
	}
}

func TestSliceWordTimestampsRebasesOverlappingWords(t *testing.T) {
	words := []tts.WordTimestamp{
		{Index: 0, Word: "早", Start: 0, End: 0.4},
		{Index: 1, Word: "中", Start: 0.8, End: 1.3},
		{Index: 2, Word: "晚", Start: 2.5, End: 3.0},
	}
	sliced := sliceWordTimestamps(words, 0.5, 1.0)
	if len(sliced) != 1 {
		t.Fatalf("sliced words = %+v", sliced)
	}
	if sliced[0].Word != "中" || sliced[0].Start < 0.29 || sliced[0].End > 0.81 {
		t.Fatalf("rebased overlapping word = %+v", sliced[0])
	}
	clamped := sliceWordTimestamps(words, 0.2, 1.0)
	if len(clamped) != 2 || clamped[0].Word != "早" || clamped[0].Start > 0.01 {
		t.Fatalf("clamped leading word = %+v", clamped)
	}
}
