package main

import "time"

// memoryAuditEntry is the redacted read-only view of a memory_control audit
// event shown in the operator console. It never carries memory text.
type memoryAuditEntry struct {
	ID        string    `json:"id"`
	Action    string    `json:"action"`
	Kind      string    `json:"kind,omitempty"`
	Count     int       `json:"count"`
	MemoryIDs []string  `json:"memoryIds,omitempty"`
	Source    string    `json:"source,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}
