package evals

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"qiuqiu/internal/interaction"
	"qiuqiu/internal/memorycontrol"
	"qiuqiu/internal/privacy"
	"qiuqiu/internal/relationship"
)

func runMemoryControlFixture(ctx context.Context, defaultMatchID string, director *relationship.Director, fixture MemoryControlFixture, baseTime time.Time) []StepResult {
	userID := fallbackUserID(fixture.UserID)
	otherUserID := strings.TrimSpace(fixture.OtherUserID)
	privacyStore := privacy.NewMemoryStore()
	privacyService := privacy.NewService(privacyStore)
	service := memorycontrol.NewService(director, interaction.NewMemoryLedger(), privacyService)
	service.WithNow(func() time.Time { return baseTime.Add(2 * time.Hour) })
	results := make([]StepResult, 0, len(fixture.Steps))
	for index, step := range fixture.Steps {
		stepResult := StepResult{ID: fmt.Sprintf("memory-control:%d:%s", index, step.Action), Kind: "memory_control"}
		fail := func(message string) {
			stepResult.Failures = append(stepResult.Failures, Failure{Category: "memory_control", Message: message})
		}
		checkError := func(err error) {
			code := ""
			if err != nil {
				code = evalErrorCode(err)
			}
			if step.ExpectError != "" {
				if err == nil || code != step.ExpectError {
					fail(fmt.Sprintf("error got %q (err=%v), want %q", code, err, step.ExpectError))
				}
				return
			}
			if err != nil {
				fail(fmt.Sprintf("unexpected error: %v", err))
			}
		}
		checkList := func(result memorycontrol.ListResult) {
			if step.ExpectTotal != nil && result.Total != *step.ExpectTotal {
				fail(fmt.Sprintf("list total got %d, want %d", result.Total, *step.ExpectTotal))
			}
			kinds := make(map[string]bool, len(result.Memories))
			for _, memory := range result.Memories {
				kinds[memory.Kind] = true
			}
			for _, kind := range step.ExpectKinds {
				if !kinds[kind] {
					fail(fmt.Sprintf("list missing kind %q", kind))
				}
			}
			for _, kind := range step.ForbidKinds {
				if kinds[kind] {
					fail(fmt.Sprintf("list contains forbidden kind %q", kind))
				}
			}
		}
		switch step.Action {
		case "list":
			result, err := service.List(ctx, userID)
			checkError(err)
			if err == nil {
				checkList(result)
			}
		case "delete_kind", "delete_kind_cross_user":
			list, err := service.List(ctx, userID)
			if err != nil {
				fail(fmt.Sprintf("list before delete: %v", err))
				results = append(results, stepResult)
				continue
			}
			var targetID string
			for _, memory := range list.Memories {
				if memory.Kind == step.Kind {
					targetID = memory.ID
					break
				}
			}
			if targetID == "" {
				fail(fmt.Sprintf("no memory of kind %q to delete", step.Kind))
				results = append(results, stepResult)
				continue
			}
			actor := userID
			if step.Action == "delete_kind_cross_user" {
				actor = otherUserID
				if actor == "" {
					actor = "eval-other-user"
				}
			}
			_, err = service.Delete(ctx, actor, targetID)
			checkError(err)
		case "clear_no_confirm":
			_, err := service.Clear(ctx, userID, false)
			checkError(err)
		case "clear":
			result, err := service.Clear(ctx, userID, true)
			checkError(err)
			if err == nil && step.ExpectDeletedCount != nil && result.DeletedCount != *step.ExpectDeletedCount {
				fail(fmt.Sprintf("cleared count got %d, want %d", result.DeletedCount, *step.ExpectDeletedCount))
			}
		case "recall":
			matchID := strings.TrimSpace(step.MatchID)
			if matchID == "" {
				matchID = defaultMatchID
			}
			decision, err := director.Apply(ctx, relationship.Signal{
				ID: fmt.Sprintf("memory-control-recall:%d", index), Kind: relationship.SignalUserTurn,
				UserID: userID, MatchID: matchID, OccurredAt: baseTime.Add(time.Hour),
				User:      &relationship.UserSignal{Text: step.Text},
				Grounding: relationship.GroundedContent{Intent: "smalltalk", FactMode: relationship.FactModeNone},
			})
			if err != nil {
				fail(fmt.Sprintf("recall: %v", err))
				results = append(results, stepResult)
				continue
			}
			stepResult.Reply = strings.Join(memoryKindsOf(decision.Memories), ",")
			if step.ExpectMemoryCount != nil && len(decision.Memories) != *step.ExpectMemoryCount {
				fail(fmt.Sprintf("recalled count got %d, want %d", len(decision.Memories), *step.ExpectMemoryCount))
			}
			recalledKinds := make(map[string]bool, len(decision.Memories))
			for _, memory := range decision.Memories {
				recalledKinds[memory.Kind] = true
			}
			for _, kind := range step.ExpectKinds {
				if !recalledKinds[kind] {
					fail(fmt.Sprintf("recall missing kind %q", kind))
				}
			}
			for _, kind := range step.ForbidKinds {
				if recalledKinds[kind] {
					fail(fmt.Sprintf("recall contains forbidden kind %q", kind))
				}
			}
		case "privacy_delete":
			if _, err := privacyService.RequestDeletion(ctx, userID, "eval"); err != nil {
				fail(fmt.Sprintf("request deletion: %v", err))
			} else if err := privacyService.ProcessDeletion(ctx, userID); err != nil {
				fail(fmt.Sprintf("process deletion: %v", err))
			}
		default:
			fail(fmt.Sprintf("unsupported memory control action %q", step.Action))
		}
		results = append(results, stepResult)
	}
	return results
}

func memoryKindsOf(memories []relationship.RelationshipMemory) []string {
	kinds := make([]string, 0, len(memories))
	for _, memory := range memories {
		kinds = append(kinds, memory.Kind)
	}
	return kinds
}

func evalErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, relationship.ErrMemoryNotFound):
		return "not_found"
	case errors.Is(err, memorycontrol.ErrInvalidMemoryID):
		return "invalid_memory_id"
	case errors.Is(err, memorycontrol.ErrInvalidAction):
		return "invalid_action"
	case errors.Is(err, memorycontrol.ErrConfirmationRequired):
		return "confirmation_required"
	case errors.Is(err, privacy.ErrDeletionInProgress):
		return "deletion_in_progress"
	case errors.Is(err, privacy.ErrDataDeleted):
		return "data_deleted"
	default:
		return "error"
	}
}
