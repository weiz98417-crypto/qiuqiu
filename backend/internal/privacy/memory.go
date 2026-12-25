package privacy

import (
	"context"
	"sync"
	"time"
)

type MemoryStore struct {
	mu     sync.Mutex
	status map[string]Status
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{status: make(map[string]Status)}
}

func (s *MemoryStore) Status(_ context.Context, userID string) (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if status, ok := s.status[userID]; ok {
		return status, nil
	}
	return Status{UserID: userID, Status: "active", Scope: "all"}, nil
}

func (s *MemoryStore) StatusByJob(_ context.Context, jobID string) (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, status := range s.status {
		if status.JobID == jobID {
			return status, nil
		}
	}
	return Status{}, ErrNotFound
}

func (s *MemoryStore) Export(_ context.Context, userID string) (Export, error) {
	s.mu.Lock()
	status := s.status[userID]
	s.mu.Unlock()
	if status.Status == "pending" || status.Status == "failed" {
		return Export{}, ErrDeletionInProgress
	}
	if status.Status == "completed" {
		return Export{}, ErrDataDeleted
	}
	return Export{UserID: userID, ExportedAt: time.Now().UTC()}, nil
}

func (s *MemoryStore) RequestDeletion(_ context.Context, userID, reason string) (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.status[userID]; ok && existing.Status == "completed" {
		return existing, nil
	}
	now := time.Now().UTC()
	if existing, ok := s.status[userID]; ok && (existing.Status == "pending" || existing.Status == "failed") {
		existing.Status = "pending"
		existing.Reason = "user_request"
		existing.Error = ""
		s.status[userID] = existing
		return existing, nil
	}
	status := Status{UserID: userID, JobID: NewJobID(), Status: "pending", Scope: "all", Reason: "user_request", RequestedAt: now}
	s.status[userID] = status
	return status, nil
}

func (s *MemoryStore) ProcessDeletion(_ context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := s.status[userID]
	if status.UserID == "" {
		return ErrNotFound
	}
	if status.Status == "completed" {
		return nil
	}
	status.UserID = userID
	if status.JobID == "" {
		status.JobID = NewJobID()
	}
	status.Scope = "all"
	status.Status = "completed"
	status.CompletedAt = time.Now().UTC()
	s.status[userID] = status
	return nil
}

func (s *MemoryStore) DueDeletions(_ context.Context, limit int) ([]DeletionJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs := []DeletionJob{}
	for _, status := range s.status {
		if status.Status == "completed" {
			continue
		}
		status.Attempts++
		s.status[status.UserID] = status
		jobs = append(jobs, DeletionJob{Status: status})
		if len(jobs) >= limit {
			break
		}
	}
	return jobs, nil
}

func (s *MemoryStore) PurgeLocal(context.Context, string) error { return nil }
func (s *MemoryStore) FinishDeletion(ctx context.Context, job DeletionJob) error {
	return s.ProcessDeletion(ctx, job.UserID)
}
func (s *MemoryStore) RetryDeletion(_ context.Context, job DeletionJob, code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := s.status[job.UserID]
	status.Status = "failed"
	status.Error = code
	s.status[job.UserID] = status
	return nil
}

func (s *MemoryStore) CleanupExpired(context.Context) error {
	return nil
}
