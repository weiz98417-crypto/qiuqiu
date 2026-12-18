package memorycontrol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"qiuqiu/internal/interaction"
	"qiuqiu/internal/privacy"
	"qiuqiu/internal/relationship"
)

var (
	ErrInvalidAction        = errors.New("invalid memory control action")
	ErrInvalidMemoryID      = errors.New("invalid memory id")
	ErrConfirmationRequired = errors.New("confirmation is required")
)

// RelationshipController is implemented by relationship.Director.
type RelationshipController interface {
	ListMemories(ctx context.Context, userID string) ([]relationship.RelationshipMemory, time.Time, error)
	DeleteMemory(ctx context.Context, userID, memoryID string, now time.Time) (relationship.MemoryDeletion, error)
	ClearMemories(ctx context.Context, userID string, now time.Time) (relationship.MemoryDeletion, error)
}

// PrivacyStatusReader is implemented by privacy.Service.
type PrivacyStatusReader interface {
	Status(ctx context.Context, userID string) (privacy.Status, error)
}

type Service struct {
	controller RelationshipController
	audit      interaction.Ledger
	privacy    PrivacyStatusReader
	now        func() time.Time
}

func NewService(controller RelationshipController, audit interaction.Ledger, privacyReader PrivacyStatusReader) *Service {
	return &Service{
		controller: controller,
		audit:      audit,
		privacy:    privacyReader,
		now:        func() time.Time { return time.Now().UTC() },
	}
}

func (s *Service) WithNow(now func() time.Time) *Service {
	if s != nil && now != nil {
		s.now = now
	}
	return s
}

type MemoryView struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	KindLabel  string     `json:"kindLabel"`
	Summary    string     `json:"summary"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	Source     string     `json:"source"`
}

type ListResult struct {
	Memories  []MemoryView `json:"memories"`
	Total     int          `json:"total"`
	UpdatedAt time.Time    `json:"updatedAt"`
}

type DeleteResult struct {
	Deleted       bool   `json:"deleted"`
	ID            string `json:"id"`
	IndexDegraded bool   `json:"indexDegraded,omitempty"`
}

type ClearResult struct {
	DeletedCount  int  `json:"deletedCount"`
	IndexDegraded bool `json:"indexDegraded,omitempty"`
}

func (s *Service) List(ctx context.Context, userID string) (ListResult, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return ListResult{}, errors.New("user id is required")
	}
	if err := s.checkPrivacy(ctx, userID); err != nil {
		return ListResult{}, err
	}
	memories, updatedAt, err := s.controller.ListMemories(ctx, userID)
	if err != nil {
		return ListResult{}, err
	}
	result := ListResult{Memories: make([]MemoryView, 0, len(memories)), Total: len(memories), UpdatedAt: updatedAt}
	for _, memory := range memories {
		result.Memories = append(result.Memories, MemoryView{
			ID:         memory.ID,
			Kind:       memory.Kind,
			KindLabel:  KindLabel(memory.Kind),
			Summary:    friendlySummary(memory),
			CreatedAt:  memory.CreatedAt,
			LastUsedAt: memory.LastUsedAt,
			Source:     SourceLabel(memory),
		})
	}
	return result, nil
}

func (s *Service) Delete(ctx context.Context, userID, memoryID string) (DeleteResult, error) {
	userID = strings.TrimSpace(userID)
	memoryID = strings.TrimSpace(memoryID)
	if !validMemoryID(memoryID) {
		return DeleteResult{}, ErrInvalidMemoryID
	}
	if err := s.checkPrivacy(ctx, userID); err != nil {
		return DeleteResult{}, err
	}
	now := s.now().UTC()
	deletion, err := s.controller.DeleteMemory(ctx, userID, memoryID, now)
	if err != nil {
		return DeleteResult{}, err
	}
	s.recordAudit(ctx, interaction.Event{
		ID:             memoryControlEventID(userID, "delete", memoryID, now),
		Kind:           interaction.KindMemoryControl,
		SignalID:       "memory_control:delete",
		UserID:         userID,
		MatchID:        deletion.MatchID,
		Source:         "memory_control",
		DeliveryReason: "delete",
		MemoryAction:   "delete",
		MemoryKind:     deletion.MemoryKind,
		MemoryCount:    1,
		FactIDs:        hashMemoryIDs(deletion.DeletedIDs),
		CreatedAt:      now,
	})
	return DeleteResult{Deleted: true, ID: memoryID, IndexDegraded: deletion.IndexDegraded}, nil
}

func (s *Service) Clear(ctx context.Context, userID string, confirm bool) (ClearResult, error) {
	userID = strings.TrimSpace(userID)
	if !confirm {
		return ClearResult{}, ErrConfirmationRequired
	}
	if err := s.checkPrivacy(ctx, userID); err != nil {
		return ClearResult{}, err
	}
	now := s.now().UTC()
	deletion, err := s.controller.ClearMemories(ctx, userID, now)
	if err != nil {
		return ClearResult{}, err
	}
	s.recordAudit(ctx, interaction.Event{
		ID:             memoryControlEventID(userID, "clear", "all", now),
		Kind:           interaction.KindMemoryControl,
		SignalID:       "memory_control:clear",
		UserID:         userID,
		MatchID:        deletion.MatchID,
		Source:         "memory_control",
		DeliveryReason: "clear",
		MemoryAction:   "clear",
		MemoryCount:    deletion.DeletedCount,
		FactIDs:        hashMemoryIDs(deletion.DeletedIDs),
		CreatedAt:      now,
	})
	return ClearResult{DeletedCount: deletion.DeletedCount, IndexDegraded: deletion.IndexDegraded}, nil
}

func (s *Service) checkPrivacy(ctx context.Context, userID string) error {
	if s == nil || s.privacy == nil {
		return nil
	}
	status, err := s.privacy.Status(ctx, userID)
	if err != nil {
		return err
	}
	switch status.Status {
	case "completed":
		return privacy.ErrDataDeleted
	case "pending", "failed":
		return privacy.ErrDeletionInProgress
	default:
		return nil
	}
}

func (s *Service) recordAudit(ctx context.Context, event interaction.Event) {
	if s == nil || s.audit == nil || event.ID == "" {
		return
	}
	_, _ = s.audit.Append(ctx, event)
}

// KindLabel maps internal memory kinds to user-friendly category labels.
func KindLabel(kind string) string {
	switch kind {
	case relationship.MemoryKindTasteEvidence:
		return "偏好"
	case relationship.MemoryKindOpenThread:
		return "未完话题"
	case relationship.MemoryKindSharedMoment:
		return "共同瞬间"
	case relationship.MemoryKindMatchEpisode:
		return "比赛回忆"
	case relationship.MemoryKindBoundary, relationship.MemoryKindProcedure:
		return "相处规则"
	default:
		return "其他"
	}
}

// SourceLabel gives the broad source category without exposing internal IDs.
func SourceLabel(memory relationship.RelationshipMemory) string {
	if strings.TrimSpace(memory.MatchID) != "" {
		return "match"
	}
	return "conversation"
}

func friendlySummary(memory relationship.RelationshipMemory) string {
	switch memory.Kind {
	case relationship.MemoryKindTasteEvidence:
		var payload relationship.TasteMemoryPayload
		if json.Unmarshal(memory.Payload, &payload) == nil && strings.TrimSpace(payload.Subject) != "" {
			if payload.Direction == "dislike" {
				return "不喜欢" + strings.TrimSpace(payload.Subject)
			}
			return "喜欢" + strings.TrimSpace(payload.Subject)
		}
	case relationship.MemoryKindOpenThread:
		var payload relationship.OpenThreadMemoryPayload
		if json.Unmarshal(memory.Payload, &payload) == nil && strings.TrimSpace(payload.Topic) != "" {
			return strings.TrimSpace(payload.Topic)
		}
	case relationship.MemoryKindSharedMoment:
		var payload relationship.SharedMomentMemoryPayload
		if json.Unmarshal(memory.Payload, &payload) == nil && strings.TrimSpace(payload.Summary) != "" {
			return strings.TrimSpace(payload.Summary)
		}
	case relationship.MemoryKindMatchEpisode:
		var payload relationship.MatchEpisodePayload
		if json.Unmarshal(memory.Payload, &payload) == nil {
			if strings.TrimSpace(payload.Summary) != "" {
				return strings.TrimSpace(payload.Summary)
			}
			if summary := relationship.BuildMatchEpisodeSummary(payload.Phase, payload.HomeTeam, payload.AwayTeam, payload.Score, payload.KeyEvents, payload.UserMoments); summary != "" {
				return summary
			}
		}
	case relationship.MemoryKindBoundary:
		var payload relationship.BoundaryMemoryPayload
		if json.Unmarshal(memory.Payload, &payload) == nil {
			if payload.Scope == "work_details" && payload.Rule == "do_not_ask" {
				return "不打听工作细节"
			}
			if payload.Scope == "profanity" && payload.Rule == "disabled" {
				return "不说脏话"
			}
			if strings.HasPrefix(payload.Scope, "banter:") {
				return "别拿这个开玩笑"
			}
		}
		return "按你提过的相处方式来"
	case relationship.MemoryKindProcedure:
		var payload relationship.ProcedureMemoryPayload
		if json.Unmarshal(memory.Payload, &payload) == nil {
			switch payload.Category {
			case "over_analysis":
				return "少讲大道理，别啰嗦"
			case "repetition":
				return "别重复同一类话"
			case "banter_boundary":
				return "不开越界的玩笑"
			}
		}
		return "调整聊天方式"
	}
	return "一条陪你记下的小事"
}

func validMemoryID(memoryID string) bool {
	if memoryID == "" || len(memoryID) > 128 {
		return false
	}
	for _, r := range memoryID {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '/' || r == '\\' {
			return false
		}
	}
	return true
}

// HashMemoryID returns a redacted, non-reversible memory identifier suitable
// for append-only audit events.
func HashMemoryID(memoryID string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(memoryID)))
	return "mh_" + hex.EncodeToString(sum[:8])
}

func hashMemoryIDs(memoryIDs []string) []string {
	hashed := make([]string, 0, len(memoryIDs))
	seen := make(map[string]bool, len(memoryIDs))
	for _, id := range memoryIDs {
		value := HashMemoryID(id)
		if seen[value] {
			continue
		}
		seen[value] = true
		hashed = append(hashed, value)
	}
	return hashed
}

func memoryControlEventID(userID, action, target string, now time.Time) string {
	return fmt.Sprintf("memory_control:%s:%s:%s:%d", userID, action, HashMemoryID(target), now.UnixNano())
}
