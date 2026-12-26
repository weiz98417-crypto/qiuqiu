package companion

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"qiuqiu/internal/interaction"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/memory"
)

func stableMomentID(userID, matchID, source string, kind memory.MomentKind) string {
	payload := strings.TrimSpace(userID) + "\x00" + strings.TrimSpace(matchID) + "\x00" + strings.TrimSpace(source) + "\x00" + string(kind)
	digest := sha256.Sum256([]byte(payload))
	return "moment_" + hex.EncodeToString(digest[:16])
}

func ReflectionMoments(event interaction.Event) []memory.Moment {
	if event.Kind != interaction.KindTurnPlanned || event.Source != string(TurnKindUser) || event.Stale {
		return nil
	}
	var trace Trace
	if len(event.TracePayload) == 0 || json.Unmarshal(event.TracePayload, &trace) != nil {
		return nil
	}
	if trace.UserID != event.UserID || trace.MatchID != event.MatchID || trace.ID != event.TraceID || trace.CreatedAt.IsZero() {
		return nil
	}
	if signalID := strings.TrimSpace(event.SignalID); signalID != "" && len(signalID) <= 256 && event.TraceID != stableTraceID(event.UserID, event.MatchID, signalID) {
		return nil
	}
	return userTurnMemoryMoments(MessageRequest{
		SignalID: event.SignalID,
		UserID:   event.UserID,
		MatchID:  event.MatchID,
		Text:     event.InputText,
		Now:      trace.CreatedAt,
	}, Response{Intent: trace.Intent, Trace: trace})
}

func ReflectionMatchMoments(event interaction.Event, fact matchstate.MatchEvent, snapshot matchstate.Snapshot) []memory.Moment {
	if event.Kind != interaction.KindTurnPlanned || event.Source != string(TurnKindMatchEvent) || event.Stale || event.MatchID != fact.MatchID || event.UserID == "" || fact.ID == "" {
		return nil
	}
	if event.SignalID != fact.ID || !containsString(event.FactIDs, fact.ID) || (snapshot.MatchID != "" && snapshot.MatchID != fact.MatchID) {
		return nil
	}
	if event.FactRevision != fmt.Sprintf("%d:%s", fact.FactRevision, fact.FactStatus) || event.CreatedAt.IsZero() {
		return nil
	}
	occurredAt := event.CreatedAt
	if len(event.TracePayload) > 0 {
		var trace Trace
		if json.Unmarshal(event.TracePayload, &trace) != nil || trace.ID != event.TraceID || trace.UserID != event.UserID || trace.MatchID != event.MatchID || trace.CreatedAt.IsZero() {
			return nil
		}
		occurredAt = trace.CreatedAt
	}
	moment, ok := matchEventMemoryMoment(MatchEventRequest{UserID: event.UserID, Event: fact, Snapshot: snapshot, Now: occurredAt})
	if !ok {
		return nil
	}
	return []memory.Moment{moment}
}
