package tts

import (
	"strings"
	"testing"
)

func TestSplitReplySplitsSentencesAndPreservesContent(t *testing.T) {
	text := "球进了！这脚传球太漂亮了。你看这个跑位？"
	segments := SplitReply(text)
	if len(segments) < 3 {
		t.Fatalf("segments = %#v", segments)
	}
	if segments[0] != "球进了！" {
		t.Fatalf("first segment = %q", segments[0])
	}
	if strings.Join(segments, "") != text {
		t.Fatalf("segments lost content: %#v", segments)
	}
}

func TestSplitReplySplitsFirstLongClauseEarly(t *testing.T) {
	text := "这脚传球真的很漂亮，完全把防线拉开了。"
	segments := SplitReply(text)
	if len(segments) < 2 {
		t.Fatalf("segments = %#v", segments)
	}
	if segments[0] != "这脚传球真的很漂亮，" || segments[1] != "完全把防线拉开了。" {
		t.Fatalf("unexpected segments: %#v", segments)
	}
}

func TestSplitReplySplitsFirstLongClauseAfterShortSentence(t *testing.T) {
	text := "球进了！这脚传球真的很漂亮，完全把防线拉开了。"
	segments := SplitReply(text)
	if len(segments) != 3 {
		t.Fatalf("segments = %#v", segments)
	}
	if segments[0] != "球进了！" || segments[1] != "这脚传球真的很漂亮，" || segments[2] != "完全把防线拉开了。" {
		t.Fatalf("unexpected segments: %#v", segments)
	}
}

func TestSplitReplyDoesNotEarlySplitShortFirstClause(t *testing.T) {
	text := "好，继续看。"
	segments := SplitReply(text)
	if len(segments) != 1 || segments[0] != text {
		t.Fatalf("short clause should not split early: %#v", segments)
	}
}

func TestSplitReplyHandlesPlainTextAndWhitespace(t *testing.T) {
	if got := SplitReply("   "); got != nil {
		t.Fatalf("blank text segments = %#v", got)
	}
	segments := SplitReply("  陪你看球  ")
	if len(segments) != 1 || segments[0] != "陪你看球" {
		t.Fatalf("plain text segments = %#v", segments)
	}
}
