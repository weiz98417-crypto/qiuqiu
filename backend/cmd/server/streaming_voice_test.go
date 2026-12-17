package main

import (
	"context"
	"sync"
	"testing"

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
