package main

import (
	"context"
	"strconv"
	"strings"

	"qiuqiu/internal/config"
	"qiuqiu/internal/memorycontrol"
)

func boolField(message map[string]interface{}, key string) (bool, bool) {
	raw, ok := message[key]
	if !ok {
		return false, false
	}
	switch value := raw.(type) {
	case bool:
		return value, true
	case string:
		parsed, err := strconv.ParseBool(strings.TrimSpace(value))
		return parsed, err == nil
	default:
		return false, false
	}
}

// handleMemoryControlMessage serves WS memory_control list/delete/clear via the
// same application service used by REST /api/me/memories. It returns true when
// the connection should be closed due to an identity mismatch.
func handleMemoryControlMessage(ctx context.Context, writer *wsWriter, identity *connectionIdentity, cfg *config.Config, service *memorycontrol.Service, req map[string]interface{}) bool {
	action := strings.TrimSpace(str(req, "action"))
	userID, identityMatches := connectionUserID(identity, cfg, str(req, "userId"))
	if !identityMatches {
		writer.SendJSON(map[string]string{"type": "auth_error", "reason": "user identity does not match session"})
		return true
	}
	if userID == "" {
		writer.SendJSON(map[string]interface{}{
			"type": "memory_control_result", "action": action, "ok": false, "error": "unauthorized",
		})
		return false
	}
	if service == nil {
		writer.SendJSON(map[string]interface{}{
			"type": "memory_control_result", "action": action, "ok": false, "error": "memory_control_unavailable",
		})
		return false
	}
	switch action {
	case "list":
		result, err := service.List(ctx, userID)
		if err != nil {
			writer.SendJSON(map[string]interface{}{
				"type": "memory_control_result", "action": action, "ok": false, "error": memoryControlErrorCode(err),
			})
			return false
		}
		writer.SendJSON(map[string]interface{}{
			"type": "memory_control_result", "action": "list", "ok": true,
			"memories": result.Memories, "total": result.Total, "updatedAt": result.UpdatedAt,
		})
	case "delete":
		result, err := service.Delete(ctx, userID, strings.TrimSpace(str(req, "memoryId")))
		if err != nil {
			writer.SendJSON(map[string]interface{}{
				"type": "memory_control_result", "action": action, "ok": false, "error": memoryControlErrorCode(err),
			})
			return false
		}
		writer.SendJSON(map[string]interface{}{
			"type": "memory_control_result", "action": "delete", "ok": true,
			"deleted": result.Deleted, "id": result.ID,
		})
	case "clear":
		confirm, _ := boolField(req, "confirm")
		result, err := service.Clear(ctx, userID, confirm)
		if err != nil {
			writer.SendJSON(map[string]interface{}{
				"type": "memory_control_result", "action": action, "ok": false, "error": memoryControlErrorCode(err),
			})
			return false
		}
		writer.SendJSON(map[string]interface{}{
			"type": "memory_control_result", "action": "clear", "ok": true,
			"deletedCount": result.DeletedCount,
		})
	default:
		writer.SendJSON(map[string]interface{}{
			"type": "memory_control_result", "action": action, "ok": false, "error": memoryControlErrorCode(memorycontrol.ErrInvalidAction),
		})
	}
	return false
}
