package companion

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qiuqiu/internal/encyclopedia"
	"qiuqiu/internal/knowledge"
	"qiuqiu/internal/matchstate"
)

type stubEncyclopedia struct {
	res encyclopedia.SearchResult
}

func (s stubEncyclopedia) HybridSearch(_ context.Context, _ string, _ int) (encyclopedia.SearchResult, error) {
	return s.res, nil
}

type stubWebSearch struct {
	enabled bool
	reply   string
	called  int
}

func (s *stubWebSearch) Enabled() bool { return s.enabled }
func (s *stubWebSearch) Search(_ context.Context, _ string) (string, error) {
	s.called++
	return s.reply, nil
}

func TestKnowledgeQuestionCuratedWinsOverEncyclopediaAt075(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "rule-offside.yaml"), []byte(`id: rule-offside
topics: ["越位"]
answer: "策展标准越位口径。"
source: "IFAB"
confidence: 0.90
`), 0o644)
	lib, err := knowledge.Load(dir, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	agent := NewAgent(NewStoreMemoryTools(matchstate.NewStore())).
		WithKnowledge(lib).
		WithEncyclopedia(stubEncyclopedia{
			res: encyclopedia.SearchResult{
				Hits: []encyclopedia.SearchHit{{TitlePath: "百科越位", Body: "百科长文"}},
			},
		}, nil)

	h, err := agent.handleKnowledgeQuestion(&userTurn{
		ctx:   context.Background(),
		req:   AgentBoundaryRequest{MatchID: "lounge", UserID: "u1", Text: "越位规则怎么算"},
		trace: &Trace{ID: "t1"},
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if h.reply != "策展标准越位口径。" {
		t.Fatalf("expected curated >= 0.75 to win, got %q", h.reply)
	}
}

func TestKnowledgeQuestionFallsThroughToEncyclopediaOnCuratedMiss(t *testing.T) {
	agent := NewAgent(NewStoreMemoryTools(matchstate.NewStore())).
		WithEncyclopedia(stubEncyclopedia{
			res: encyclopedia.SearchResult{
				Hits: []encyclopedia.SearchHit{{
					SourceKind: "encyclopedia",
					SourcePath: "tactics/高位压迫.md",
					TitlePath:  "高位压迫：从萨基到克洛普",
					Body:       "克洛普在多特与利物浦打造了极具压迫感的重金属逼抢体系。",
				}},
				Citations: []encyclopedia.CitationRef{{SourcePath: "tactics/高位压迫.md", TitlePath: "高位压迫：从萨基到克洛普"}},
			},
		}, nil)

	tr := &Trace{ID: "t2"}
	h, err := agent.handleKnowledgeQuestion(&userTurn{
		ctx:   context.Background(),
		req:   AgentBoundaryRequest{MatchID: "lounge", UserID: "u1", Text: "克洛普的高位压迫是什么"},
		trace: tr,
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !strings.Contains(h.reply, "克洛普") || tr.Reason != ReasonEncyclopediaAnswered {
		t.Fatalf("unexpected reply=%q reason=%q", h.reply, tr.Reason)
	}
}

type liveSnapshotTools struct {
	MemoryTools
	snap matchstate.Snapshot
}

func (t liveSnapshotTools) Snapshot(_ context.Context, _ string) (matchstate.Snapshot, error) {
	return t.snap, nil
}

func TestWebSearchBlockedDuringLiveInPlayMatch(t *testing.T) {
	tools := liveSnapshotTools{
		MemoryTools: NewStoreMemoryTools(matchstate.NewStore()),
		snap:        matchstate.Snapshot{MatchID: "m-live", HomeTeam: "德国", AwayTeam: "西班牙", Period: "first_half"},
	}

	ws := &stubWebSearch{enabled: true, reply: "最新转会官宣。"}
	agent := NewAgent(tools).
		WithEncyclopedia(stubEncyclopedia{res: encyclopedia.SearchResult{NoMatch: true}}, nil).
		WithWebSearch(ws)

	// 赛中应禁用 web_search（防剧透）
	_, _ = agent.handleKnowledgeQuestion(&userTurn{
		ctx:   context.Background(),
		req:   AgentBoundaryRequest{MatchID: "m-live", UserID: "u1", Text: "今天刚官宣的转会是谁"},
		trace: &Trace{ID: "t3"},
	})
	if ws.called != 0 {
		t.Fatalf("web_search must NOT run during in-play match, called=%d", ws.called)
	}

	// 日常模式 lounge 允许 web_search 兜底
	h, _ := agent.handleKnowledgeQuestion(&userTurn{
		ctx:   context.Background(),
		req:   AgentBoundaryRequest{MatchID: "lounge", UserID: "u1", Text: "今天刚官宣的转会是谁"},
		trace: &Trace{ID: "t4"},
	})
	if ws.called != 1 || !strings.Contains(h.reply, "最新转会官宣") {
		t.Fatalf("expected lounge web_search fallback, called=%d reply=%q", ws.called, h.reply)
	}
}
