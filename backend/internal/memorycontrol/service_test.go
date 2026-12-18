package memorycontrol

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/interaction"
	"qiuqiu/internal/memoryindex"
	"qiuqiu/internal/privacy"
	"qiuqiu/internal/relationship"
)

type fixture struct {
	repository *relationship.MemoryRepository
	director   *relationship.Director
	index      *memoryindex.Service
	ledger     *interaction.MemoryLedger
	privacy    *privacy.MemoryStore
	service    *Service
	now        time.Time
}

func newFixture() *fixture {
	repository := relationship.NewMemoryRepository()
	index := memoryindex.NewService(memoryindex.NewMemoryStore(), nil)
	director := relationship.NewDirector(repository).
		WithMemoryRecallIndex(index).
		WithMemoryIndexSync(index)
	ledger := interaction.NewMemoryLedger()
	privacyStore := privacy.NewMemoryStore()
	service := NewService(director, ledger, privacy.NewService(privacyStore))
	now := time.Now().UTC()
	service.WithNow(func() time.Time { return now })
	return &fixture{repository: repository, director: director, index: index, ledger: ledger, privacy: privacyStore, service: service, now: now}
}

func (f *fixture) seed(t *testing.T, userID string) {
	t.Helper()
	ctx := context.Background()
	for _, signal := range []relationship.Signal{
		{ID: userID + "-taste", Kind: relationship.SignalUserTurn, UserID: userID, MatchID: "match-1", OccurredAt: f.now,
			User: &relationship.UserSignal{Text: "我更吃高位压迫这一套"}, Grounding: relationship.GroundedContent{Intent: "personal_share", FactMode: relationship.FactModeNone}},
		{ID: userID + "-thread", Kind: relationship.SignalUserTurn, UserID: userID, MatchID: "match-1", OccurredAt: f.now.Add(time.Second),
			User: &relationship.UserSignal{Text: "高位压迫轮转，下场接着聊"}, Grounding: relationship.GroundedContent{Intent: "smalltalk", FactMode: relationship.FactModeNone}},
		{ID: userID + "-boundary", Kind: relationship.SignalUserTurn, UserID: userID, MatchID: "match-1", OccurredAt: f.now.Add(2 * time.Second),
			User: &relationship.UserSignal{Text: "别问工作细节"}, Grounding: relationship.GroundedContent{Intent: "smalltalk", FactMode: relationship.FactModeNone}},
	} {
		if _, err := f.director.Apply(ctx, signal); err != nil {
			t.Fatalf("seed %s: %v", signal.ID, err)
		}
	}
	if _, err := f.director.Apply(ctx, relationship.Signal{
		ID: userID + "-episode", Kind: relationship.SignalMatchEvent, UserID: userID, MatchID: "match-1", OccurredAt: f.now.Add(3 * time.Second),
		Episode: &relationship.MatchEpisodeInput{
			MatchID: "match-1", Phase: "fulltime", HomeTeam: "西班牙", AwayTeam: "德国", Score: "2-1",
			KeyEvents: []relationship.MatchEpisodeEvent{{EventID: "goal-1", EventType: "goal", Description: "佩德里破门"}},
		},
	}); err != nil {
		t.Fatalf("seed episode: %v", err)
	}
}

func TestListReturnsUserFriendlyGroupedViewsWithoutInternalPayload(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	f.seed(t, "user-1")
	f.seed(t, "user-2")

	result, err := f.service.List(ctx, "user-1")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if result.Total != 4 || len(result.Memories) != 4 || result.UpdatedAt.IsZero() {
		t.Fatalf("list result = %+v", result)
	}
	labels := make([]string, 0, len(result.Memories))
	for _, memory := range result.Memories {
		labels = append(labels, memory.KindLabel)
		if memory.ID == "" || memory.Summary == "" || memory.CreatedAt.IsZero() || memory.Source == "" {
			t.Fatalf("incomplete view = %+v", memory)
		}
		if strings.Contains(memory.Summary, "memory_") || strings.Contains(memory.Summary, `"subject"`) || strings.Contains(memory.Summary, "embedding") {
			t.Fatalf("summary leaks internal content: %+v", memory)
		}
	}
	if labels[0] != "偏好" || labels[1] != "未完话题" || labels[2] != "比赛回忆" || labels[3] != "相处规则" {
		t.Fatalf("labels = %v", labels)
	}
	raw, _ := json.Marshal(result)
	if strings.Contains(string(raw), "payload") || strings.Contains(string(raw), "userId") || strings.Contains(string(raw), "embedding") {
		t.Fatalf("list JSON leaks internal fields: %s", raw)
	}
	if !strings.Contains(string(raw), "喜欢高位压迫") || !strings.Contains(string(raw), "和你看的西班牙 2-1 德国") || !strings.Contains(string(raw), "不打听工作细节") {
		t.Fatalf("list JSON missing friendly summaries: %s", raw)
	}
}

func TestDeleteWritesRedactedAuditAndRemovesRecall(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	f.seed(t, "user-1")
	f.seed(t, "user-2")
	list, _ := f.service.List(ctx, "user-1")
	rawIDs := make([]string, 0, len(list.Memories))
	for _, memory := range list.Memories {
		rawIDs = append(rawIDs, memory.ID)
	}
	var target MemoryView
	for _, memory := range list.Memories {
		if memory.Kind == relationship.MemoryKindTasteEvidence {
			target = memory
		}
	}
	if target.ID == "" {
		t.Fatal("missing taste memory")
	}
	if _, err := f.service.Delete(ctx, "user-2", target.ID); !errors.Is(err, relationship.ErrMemoryNotFound) {
		t.Fatalf("cross-user delete error = %v", err)
	}
	result, err := f.service.Delete(ctx, "user-1", target.ID)
	if err != nil || !result.Deleted || result.ID != target.ID {
		t.Fatalf("delete = %+v err=%v", result, err)
	}
	events, err := f.ledger.ListUser(ctx, "user-1", 10)
	if err != nil {
		t.Fatalf("ledger list: %v", err)
	}
	var audit *interaction.Event
	for index := range events {
		if events[index].Kind == interaction.KindMemoryControl {
			audit = &events[index]
		}
	}
	if audit == nil {
		t.Fatalf("missing audit event: %+v", events)
	}
	if audit.MemoryAction != "delete" || audit.MemoryKind != relationship.MemoryKindTasteEvidence || audit.MemoryCount != 1 || audit.Source != "memory_control" || audit.MatchID != "match-1" {
		t.Fatalf("audit event = %+v", audit)
	}
	raw, _ := json.Marshal(audit)
	for _, forbidden := range []string{target.ID, target.Summary, "高位压迫", "embedding", `"payload"`} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("audit leaked %q: %s", forbidden, raw)
		}
	}
	if len(audit.FactIDs) != 1 || !strings.HasPrefix(audit.FactIDs[0], "mh_") {
		t.Fatalf("audit memory id hash = %v", audit.FactIDs)
	}
	if audit.InputText != "" || audit.OutputText != "" {
		t.Fatalf("audit contains text: %+v", audit)
	}
	listAfter, _ := f.service.List(ctx, "user-1")
	if listAfter.Total != 3 {
		t.Fatalf("list after delete = %+v", listAfter)
	}
	if _, err := f.service.Delete(ctx, "user-1", target.ID); !errors.Is(err, relationship.ErrMemoryNotFound) {
		t.Fatalf("repeat delete error = %v", err)
	}
	if _, err := f.service.Delete(ctx, "user-1", "bad id"); !errors.Is(err, ErrInvalidMemoryID) {
		t.Fatalf("invalid id error = %v", err)
	}
}

func TestDeleteMatchEpisodeRemovesCrossMatchRecall(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	f.seed(t, "user-1")
	list, _ := f.service.List(ctx, "user-1")
	var episodeID string
	for _, memory := range list.Memories {
		if memory.Kind == relationship.MemoryKindMatchEpisode {
			episodeID = memory.ID
		}
	}
	if episodeID == "" {
		t.Fatalf("missing match_episode in %+v", list.Memories)
	}
	result, err := f.service.Delete(ctx, "user-1", episodeID)
	if err != nil || !result.Deleted {
		t.Fatalf("delete episode = %+v err=%v", result, err)
	}
	recall, err := f.director.Apply(ctx, relationship.Signal{
		ID: "recall-episode-after-delete", Kind: relationship.SignalUserTurn, UserID: "user-1", MatchID: "match-2",
		OccurredAt: f.now.Add(time.Minute), User: &relationship.UserSignal{Text: "还记得上次那场西班牙吗"},
		Grounding: relationship.GroundedContent{Intent: "smalltalk", FactMode: relationship.FactModeNone},
	})
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	for _, memory := range recall.Memories {
		if memory.Kind == relationship.MemoryKindMatchEpisode || memory.ID == episodeID {
			t.Fatalf("deleted match_episode recalled: %+v", recall.Memories)
		}
	}
	events, _ := f.ledger.ListUser(ctx, "user-1", 10)
	found := false
	for _, event := range events {
		if event.Kind == interaction.KindMemoryControl && event.MemoryKind == relationship.MemoryKindMatchEpisode {
			found = true
			if event.MemoryAction != "delete" || event.MemoryCount != 1 {
				t.Fatalf("episode audit = %+v", event)
			}
		}
	}
	if !found {
		t.Fatalf("missing match_episode delete audit: %+v", events)
	}
}

func TestClearRequiresConfirmationAuditsAndPreservesPreferences(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	if _, err := f.director.SetTalkativeness(ctx, "pref-clear", "user-1", "match-1", "set", relationship.TalkativenessQuiet, f.now); err != nil {
		t.Fatalf("set talkativeness: %v", err)
	}
	f.seed(t, "user-1")
	f.seed(t, "user-2")
	listBefore, _ := f.service.List(ctx, "user-1")
	rawIDs := make([]string, 0, len(listBefore.Memories))
	for _, memory := range listBefore.Memories {
		rawIDs = append(rawIDs, memory.ID)
	}
	if _, err := f.service.Clear(ctx, "user-1", false); !errors.Is(err, ErrConfirmationRequired) {
		t.Fatalf("clear without confirm error = %v", err)
	}
	if list, _ := f.service.List(ctx, "user-1"); list.Total != 4 {
		t.Fatalf("unconfirmed clear mutated memories: %+v", list)
	}
	result, err := f.service.Clear(ctx, "user-1", true)
	if err != nil || result.DeletedCount != 4 {
		t.Fatalf("clear = %+v err=%v", result, err)
	}
	if list, _ := f.service.List(ctx, "user-1"); list.Total != 0 || len(list.Memories) != 0 {
		t.Fatalf("list after clear = %+v", list)
	}
	state, _ := f.repository.Load(ctx, "user-1", "match-1")
	if state.Relationship.Preferences.Talkativeness != relationship.TalkativenessQuiet {
		t.Fatalf("talkativeness lost: %+v", state.Relationship.Preferences)
	}
	if list, _ := f.service.List(ctx, "user-2"); list.Total != 4 {
		t.Fatalf("other user cleared: %+v", list)
	}
	events, _ := f.ledger.ListUser(ctx, "user-1", 10)
	found := false
	for _, event := range events {
		if event.Kind == interaction.KindMemoryControl && event.MemoryAction == "clear" {
			found = true
			if event.MemoryCount != 4 || len(event.FactIDs) != 4 || event.MatchID != "match-1" {
				t.Fatalf("clear audit = %+v", event)
			}
			raw, _ := json.Marshal(event)
			if strings.Contains(string(raw), "高位压迫") || strings.Contains(string(raw), "佩德里") {
				t.Fatalf("clear audit leaked content: %s", raw)
			}
			for _, id := range rawIDs {
				if strings.Contains(string(raw), id) {
					t.Fatalf("clear audit leaked raw memory id %q: %s", id, raw)
				}
			}
		}
	}
	if !found {
		t.Fatalf("missing clear audit: %+v", events)
	}
	second, err := f.service.Clear(ctx, "user-1", true)
	if err != nil || second.DeletedCount != 0 {
		t.Fatalf("repeat clear = %+v err=%v", second, err)
	}
}

func TestMemoryControlRespectsPrivacyDeletionLock(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	f.seed(t, "user-1")
	list, _ := f.service.List(ctx, "user-1")
	firstID := list.Memories[0].ID
	if _, err := f.privacy.RequestDeletion(ctx, "user-1", "test"); err != nil {
		t.Fatalf("request deletion: %v", err)
	}
	if _, err := f.service.List(ctx, "user-1"); !errors.Is(err, privacy.ErrDeletionInProgress) {
		t.Fatalf("list during deletion error = %v", err)
	}
	if _, err := f.service.Delete(ctx, "user-1", firstID); !errors.Is(err, privacy.ErrDeletionInProgress) {
		t.Fatalf("delete during deletion error = %v", err)
	}
	if _, err := f.service.Clear(ctx, "user-1", true); !errors.Is(err, privacy.ErrDeletionInProgress) {
		t.Fatalf("clear during deletion error = %v", err)
	}
	if err := f.privacy.ProcessDeletion(ctx, "user-1"); err != nil {
		t.Fatalf("process deletion: %v", err)
	}
	if _, err := f.service.List(ctx, "user-1"); !errors.Is(err, privacy.ErrDataDeleted) {
		t.Fatalf("list after deletion error = %v", err)
	}
	if _, err := f.service.Delete(ctx, "user-1", firstID); !errors.Is(err, privacy.ErrDataDeleted) {
		t.Fatalf("delete after deletion error = %v", err)
	}
}
