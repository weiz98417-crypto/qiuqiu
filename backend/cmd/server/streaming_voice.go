package main

import (
	"context"
	"fmt"
	"sync"

	"qiuqiu/internal/conversation"
	"qiuqiu/internal/relationship"
	"qiuqiu/internal/tts"
)

const (
	// 24kHz mono PCM16LE is 48,000 bytes per second. Capping each emitted
	// WebSocket audio chunk at one second keeps frames/lipsync payloads bounded
	// while preserving stream continuity.
	maxStreamAudioChunkBytes = 48000
	pcmBytesPerSecond        = tts.StreamSampleRate * 2
)

type streamingSpeechSynthesizer interface {
	SynthesizeStream(ctx context.Context, text, voiceID string) (<-chan tts.StreamChunk, error)
}

type segmentBuffer struct {
	mu     sync.Mutex
	chunks []conversation.SynthesizedSpeechChunk
	done   bool
	notify chan struct{}
}

func newSegmentBuffer() *segmentBuffer {
	return &segmentBuffer{notify: make(chan struct{}, 1)}
}

func (buffer *segmentBuffer) push(chunk conversation.SynthesizedSpeechChunk) {
	buffer.mu.Lock()
	buffer.chunks = append(buffer.chunks, chunk)
	buffer.mu.Unlock()
	select {
	case buffer.notify <- struct{}{}:
	default:
	}
}

func (buffer *segmentBuffer) finish() {
	buffer.mu.Lock()
	buffer.done = true
	buffer.mu.Unlock()
	select {
	case buffer.notify <- struct{}{}:
	default:
	}
}

func (buffer *segmentBuffer) snapshot() ([]conversation.SynthesizedSpeechChunk, bool) {
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	return append([]conversation.SynthesizedSpeechChunk(nil), buffer.chunks...), buffer.done
}

// StreamResponse splits the reply into sentences/clauses, streams Breeze PCM
// segments concurrently (the provider client caps in-flight requests at two)
// and emits chunks strictly in segment order.
func (adapter responseSpeechSynthesizer) StreamResponse(ctx context.Context, text string, _ relationship.PresentationPlan) (<-chan conversation.SynthesizedSpeechChunk, error) {
	streamer, ok := adapter.synthesizer.(streamingSpeechSynthesizer)
	if !ok {
		return nil, fmt.Errorf("streaming tts unavailable")
	}
	segments := tts.SplitReply(text)
	if len(segments) == 0 {
		return nil, fmt.Errorf("empty reply text")
	}
	streamCtx, cancel := context.WithCancel(ctx)
	buffers := make([]*segmentBuffer, len(segments))
	for index := range buffers {
		buffers[index] = newSegmentBuffer()
	}
	var workers sync.WaitGroup
	for index, segmentText := range segments {
		workers.Add(1)
		go func(index int, segmentText string) {
			defer workers.Done()
			buffer := buffers[index]
			defer buffer.finish()
			stream, err := streamer.SynthesizeStream(streamCtx, segmentText, "")
			if err != nil {
				buffer.push(conversation.SynthesizedSpeechChunk{SegmentIndex: index, Err: err.Error()})
				return
			}
			chunkIndex := 0
			segmentOffsetBytes := 0
			var pending *conversation.SynthesizedSpeechChunk
			var mergedWords []tts.WordTimestamp
			for chunk := range stream {
				if chunk.Err != "" {
					buffer.push(conversation.SynthesizedSpeechChunk{SegmentIndex: index, Err: chunk.Err})
					return
				}
				if chunk.Done {
					break
				}
				if len(chunk.WordTimestamps) > 0 {
					mergedWords = tts.MergeWordTimestamps(mergedWords, chunk.WordTimestamps)
				}
				if len(chunk.Audio) == 0 {
					continue
				}
				for offset := 0; offset < len(chunk.Audio); offset += maxStreamAudioChunkBytes {
					end := offset + maxStreamAudioChunkBytes
					if end > len(chunk.Audio) {
						end = len(chunk.Audio)
					}
					audio := chunk.Audio[offset:end]
					startMs := segmentOffsetBytes * 1000 / pcmBytesPerSecond
					words := sliceWordTimestamps(mergedWords, float64(segmentOffsetBytes)/pcmBytesPerSecond, float64(len(audio))/pcmBytesPerSecond)
					timeline := tts.BuildLipsyncTimeline(audio, segmentText, words)
					current := &conversation.SynthesizedSpeechChunk{
						SegmentIndex: index,
						ChunkIndex:   chunkIndex,
						StartMs:      startMs,
						Audio:        audio,
						Lipsync: &conversation.SpeechTimeline{
							FrameMS:    timeline.FrameMS,
							Frames:     timeline.Frames,
							DurationMS: timeline.DurationMs,
						},
					}
					segmentOffsetBytes += len(audio)
					chunkIndex++
					if pending != nil {
						pending.FinalChunk = false
						buffer.push(*pending)
					}
					pending = current
				}
			}
			if pending != nil {
				pending.FinalChunk = true
				buffer.push(*pending)
			}
		}(index, segmentText)
	}
	out := make(chan conversation.SynthesizedSpeechChunk, 8)
	go func() {
		defer close(out)
		defer cancel()
		for index, buffer := range buffers {
			emitted := 0
			for {
				chunks, done := buffer.snapshot()
				for emitted < len(chunks) {
					chunk := chunks[emitted]
					emitted++
					if chunk.Err != "" {
						cancel()
						select {
						case out <- chunk:
						case <-ctx.Done():
						}
						return
					}
					select {
					case out <- chunk:
					case <-ctx.Done():
						return
					}
				}
				if done {
					break
				}
				select {
				case <-buffer.notify:
				case <-ctx.Done():
					return
				}
			}
			_ = index
		}
		workers.Wait()
	}()
	return out, nil
}

// sliceWordTimestamps keeps the words overlapping [offsetSec, offsetSec+durationSec)
// and rebases them to the chunk start so each chunk's timeline stays bounded.
func sliceWordTimestamps(words []tts.WordTimestamp, offsetSec, durationSec float64) []tts.WordTimestamp {
	if len(words) == 0 {
		return nil
	}
	endSec := offsetSec + durationSec
	out := make([]tts.WordTimestamp, 0, len(words))
	for _, word := range words {
		if word.End <= offsetSec || word.Start >= endSec {
			continue
		}
		rebased := word
		rebased.Start = word.Start - offsetSec
		rebased.End = word.End - offsetSec
		if rebased.Start < 0 {
			rebased.Start = 0
		}
		if rebased.End > durationSec {
			rebased.End = durationSec
		}
		if rebased.End <= rebased.Start {
			continue
		}
		out = append(out, rebased)
	}
	return out
}
