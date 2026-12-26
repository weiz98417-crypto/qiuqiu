package speech

import (
	"context"
	"testing"
)

func TestSemanticEndpointerRules(t *testing.T) {
	ep := NewSemanticEndpointer(nil)
	incomplete := ep.Predict(context.Background(), "我觉得阿森纳这场踢得挺好，但是")
	if incomplete.IsComplete {
		t.Fatalf("expected incomplete for trailing 但是, got %+v", incomplete)
	}
	complete := ep.Predict(context.Background(), "克洛普的高位压迫有什么特点？")
	if !complete.IsComplete || complete.Probability < 0.9 {
		t.Fatalf("expected complete for terminal question, got %+v", complete)
	}
}

func TestEvaluateBargeInFiltersShortBackchannels(t *testing.T) {
	if v := EvaluateBargeIn("嗯嗯！", 280, false); v.ShouldInterrupt {
		t.Fatalf("short backchannel must not interrupt: %+v", v)
	}
	if v := EvaluateBargeIn("对对", 350, false); v.ShouldInterrupt {
		t.Fatalf("short 对对 must not interrupt: %+v", v)
	}
	if v := EvaluateBargeIn("等一下，我问个问题", 320, false); !v.ShouldInterrupt {
		t.Fatalf("real speech must interrupt: %+v", v)
	}
	if v := EvaluateBargeIn("嗯嗯", 650, false); !v.ShouldInterrupt {
		t.Fatalf("duration >= 400ms must interrupt: %+v", v)
	}
	if v := EvaluateBargeIn("嗯", 100, true); !v.ShouldInterrupt {
		t.Fatalf("manual button must always interrupt: %+v", v)
	}
}
