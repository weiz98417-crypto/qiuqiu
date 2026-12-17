package tts

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

func pcmTone(samples int, amplitude float64) []byte {
	buffer := bytes.NewBuffer(make([]byte, 0, samples*2))
	for index := 0; index < samples; index++ {
		value := int16(math.Sin(float64(index)/8.0) * amplitude * 32767)
		_ = binary.Write(buffer, binary.LittleEndian, value)
	}
	return buffer.Bytes()
}

func TestBuildLipsyncTimelineSilenceIsClosed(t *testing.T) {
	timeline := BuildLipsyncTimeline(make([]byte, pcmBytesPerFrame*3), "你好。", nil)
	if timeline.FrameMS != LipsyncFrameMS || len(timeline.Frames) != 3 {
		t.Fatalf("unexpected timeline shape: %+v", timeline)
	}
	for index, frame := range timeline.Frames {
		if frame != 0 {
			t.Fatalf("silence frame %d = %d, want 0", index, frame)
		}
	}
}

func TestBuildLipsyncTimelineFollowsEnergyAndPunctuation(t *testing.T) {
	pcm := append(append([]byte{}, pcmTone(12000, 0.8)...), make([]byte, pcmBytesPerFrame*5)...)
	words := []WordTimestamp{{Index: 0, Word: "你好", Start: 0, End: 0.4}, {Index: 1, Word: "，", Start: 0.4, End: 0.5}}
	timeline := BuildLipsyncTimeline(pcm, "你好，", words)
	if len(timeline.Frames) == 0 {
		t.Fatal("expected frames")
	}
	nonzero := 0
	for _, frame := range timeline.Frames {
		if frame > 0 {
			nonzero++
		}
	}
	if nonzero == 0 {
		t.Fatal("voiced audio produced all-zero lipsync")
	}
	// Punctuation word window frames should be closed.
	closedIndex := int(0.42*1000) / LipsyncFrameMS
	if timeline.Frames[closedIndex] != 0 {
		t.Fatalf("punctuation frame %d = %d, want 0", closedIndex, timeline.Frames[closedIndex])
	}
}

func TestBuildLipsyncTimelineWithoutWordTimestampsClosesPunctuationAndIsDeterministic(t *testing.T) {
	pcm := pcmTone(24000, 0.6)
	first := BuildLipsyncTimeline(pcm, "这球进了，真漂亮。", nil)
	second := BuildLipsyncTimeline(pcm, "这球进了，真漂亮。", nil)
	if len(first.Frames) != len(second.Frames) {
		t.Fatalf("frame count changed between runs")
	}
	for index := range first.Frames {
		if first.Frames[index] != second.Frames[index] {
			t.Fatalf("timeline is not deterministic at frame %d: %d vs %d", index, first.Frames[index], second.Frames[index])
		}
		if first.Frames[index] > 100 {
			t.Fatalf("frame value out of range: %d", first.Frames[index])
		}
	}
	closed := 0
	for _, frame := range first.Frames {
		if frame == 0 {
			closed++
		}
	}
	if closed == 0 {
		t.Fatal("expected punctuation closure frames")
	}
}

func TestMergeWordTimestampsUsesLatestValidEntryPerIndex(t *testing.T) {
	merged := MergeWordTimestamps(
		[]WordTimestamp{{Index: 0, Word: "你好", Start: 0, End: 0.08}, {Index: 1, Word: "球球", Start: 0.2, End: 0.4}},
		[]WordTimestamp{{Index: 0, Word: "你好", Start: 0, End: 0.32}, {Index: 2, Word: "。", Start: 0.4, End: 0.5}, {Index: 1, Word: "bad", Start: 0.5, End: 0.4}},
	)
	if len(merged) != 3 {
		t.Fatalf("merged = %+v", merged)
	}
	if merged[0].End != 0.32 {
		t.Fatalf("index 0 not refreshed: %+v", merged[0])
	}
	if merged[1].Word != "球球" || merged[1].Start != 0.2 {
		t.Fatalf("invalid later entry overwrote valid entry: %+v", merged[1])
	}
	if merged[2].Word != "。" {
		t.Fatalf("index 2 missing: %+v", merged[2])
	}
}
