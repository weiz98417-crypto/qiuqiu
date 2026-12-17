package tts

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

const (
	LipsyncFrameMS = 20
	pcmSampleRate  = 24000
	pcmBytesPerFrame = pcmSampleRate * LipsyncFrameMS / 1000 * 2 // 20ms * 24kHz * 16-bit mono
)

type LipsyncTimeline struct {
	FrameMS    int     `json:"frameMs"`
	Frames     []uint8 `json:"frames"`
	DurationMs int     `json:"durationMs"`
}

// MergeWordTimestamps merges incremental Breeze word_timestamps rows by index.
// Later rows refresh earlier entries; invalid or duplicate text entries are
// resolved in favour of the latest valid start/end for each index.
func MergeWordTimestamps(rows ...[]WordTimestamp) []WordTimestamp {
	byIndex := map[int]WordTimestamp{}
	for _, row := range rows {
		for _, word := range row {
			if word.End <= word.Start || word.Start < 0 {
				continue
			}
			byIndex[word.Index] = word
		}
	}
	merged := make([]WordTimestamp, 0, len(byIndex))
	for _, word := range byIndex {
		merged = append(merged, word)
	}
	sort.Slice(merged, func(i, j int) bool {
		if merged[i].Index != merged[j].Index {
			return merged[i].Index < merged[j].Index
		}
		return merged[i].Start < merged[j].Start
	})
	return merged
}

// BuildLipsyncTimeline produces a deterministic 20ms mouth-openness timeline
// (0..100) from 24kHz PCM16LE audio, text punctuation and optional word
// timestamps. Missing timestamps degrade to energy + punctuation heuristics.
func BuildLipsyncTimeline(pcm []byte, text string, words []WordTimestamp) LipsyncTimeline {
	frameCount := 0
	if len(pcm) > 0 {
		frameCount = (len(pcm) + pcmBytesPerFrame - 1) / pcmBytesPerFrame
	}
	if frameCount == 0 {
		return LipsyncTimeline{FrameMS: LipsyncFrameMS, Frames: []uint8{}, DurationMs: 0}
	}
	frames := make([]uint8, frameCount)
	energies := make([]float64, frameCount)
	maxEnergy := 0.0
	for frame := 0; frame < frameCount; frame++ {
		start := frame * pcmBytesPerFrame
		end := start + pcmBytesPerFrame
		if end > len(pcm) {
			end = len(pcm)
		}
		var sumSquares float64
		samples := 0
		for offset := start; offset+1 < end; offset += 2 {
			sample := int16(uint16(pcm[offset]) | uint16(pcm[offset+1])<<8)
			value := float64(sample) / 32768.0
			sumSquares += value * value
			samples++
		}
		energy := 0.0
		if samples > 0 {
			energy = math.Sqrt(sumSquares / float64(samples))
		}
		energies[frame] = energy
		if energy > maxEnergy {
			maxEnergy = energy
		}
	}
	if maxEnergy <= 0.0005 {
		// Silence: keep all frames closed.
		return LipsyncTimeline{FrameMS: LipsyncFrameMS, Frames: frames, DurationMs: len(pcm) / 2 * 1000 / pcmSampleRate}
	}
	silenceThreshold := maxEnergy * 0.04
	current := 0.0
	for frame, energy := range energies {
		target := 0.0
		if energy > silenceThreshold {
			normalized := energy / maxEnergy
			if normalized > 1 {
				normalized = 1
			}
			target = math.Sqrt(normalized) * 100
		}
		if target > current {
			current += (target - current) * 0.60
		} else {
			current += (target - current) * 0.35
		}
		frames[frame] = uint8(math.Round(clampFloat(current, 0, 100)))
	}
	durationMs := len(pcm) / 2 * 1000 / pcmSampleRate
	applyPunctuationClosure(frames, durationMs, text, words)
	return LipsyncTimeline{FrameMS: LipsyncFrameMS, Frames: frames, DurationMs: durationMs}
}

func applyPunctuationClosure(frames []uint8, durationMs int, text string, words []WordTimestamp) {
	if len(frames) == 0 {
		return
	}
	if len(words) > 0 {
		for _, word := range words {
			if !isPunctuationOnly(word.Word) {
				continue
			}
			startFrame := int(word.Start*1000) / LipsyncFrameMS
			endFrame := int(word.End*1000) / LipsyncFrameMS
			if startFrame < 0 {
				startFrame = 0
			}
			if endFrame >= len(frames) {
				endFrame = len(frames) - 1
			}
			for frame := startFrame; frame <= endFrame; frame++ {
				frames[frame] = 0
			}
		}
		// Pauses >= 200ms between words close the mouth.
		for index := 1; index < len(words); index++ {
			gapStart := int(words[index-1].End * 1000)
			gapEnd := int(words[index].Start * 1000)
			if gapEnd-gapStart >= 200 {
				startFrame := gapStart / LipsyncFrameMS
				endFrame := gapEnd / LipsyncFrameMS
				if startFrame < 0 {
					startFrame = 0
				}
				if endFrame >= len(frames) {
					endFrame = len(frames) - 1
				}
				for frame := startFrame; frame <= endFrame; frame++ {
					frames[frame] = 0
				}
			}
		}
		return
	}
	// Without word timestamps, close a short window at punctuation positions
	// proportional to rune count.
	runes := []rune(text)
	if len(runes) == 0 || durationMs <= 0 {
		return
	}
	punctuationCount := 0
	for _, r := range runes {
		if unicode.IsPunct(r) {
			punctuationCount++
		}
	}
	if punctuationCount == 0 {
		return
	}
	position := 0
	for _, r := range runes {
		position++
		if !isPunctuationRune(r) {
			continue
		}
		approximateMs := durationMs * position / len(runes)
		frame := approximateMs / LipsyncFrameMS
		if frame < 0 {
			frame = 0
		}
		if frame >= len(frames) {
			frame = len(frames) - 1
		}
		frames[frame] = 0
		if frame+1 < len(frames) {
			frames[frame+1] = uint8(float64(frames[frame+1]) * 0.2)
		}
	}
}

func isPunctuationOnly(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}
	for _, r := range trimmed {
		if !unicode.IsPunct(r) && !unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

func isPunctuationRune(r rune) bool {
	switch r {
	case '，', ',', '。', '.', '！', '!', '？', '?', '；', ';', '、', '：', ':':
		return true
	default:
		return unicode.IsPunct(r)
	}
}

func clampFloat(value, low, high float64) float64 {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}
