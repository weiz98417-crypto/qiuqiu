package privacy

import "context"

type Participant struct {
	Name  string
	Purge func(context.Context, string) error
}

var userTables = []string{
	"user_sessions", "anonymous_device_identities", "conversation_turns", "agent_traces",
	"relationship_states", "relationship_memories", "match_companion_states", "interaction_decisions",
	"interaction_ledger", "delivery_ledger", "pending_match_observations", "observation_resolution_outbox",
	"memory_extraction_audit", "memory_backlog", "memory_reflection_audit", "open_threads",
	"user_preferences", "portrait_overlays", "embedding_moments", "proactive_reminders",
	"proactive_subscriptions", "user_character_settings", "user_credentials", "memory_citations",
	"journal_entries", "memory_reflection_state", "journal_generation_tasks",
	"user_affective_memories", "user_lifepool_cooldowns",
}

func UserDataTables() []string { return append([]string(nil), userTables...) }
