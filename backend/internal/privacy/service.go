package privacy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrDeletionInProgress = errors.New("user data deletion is in progress")
	ErrDataDeleted        = errors.New("user data has been deleted")
	ErrNotFound           = errors.New("privacy record not found")
)

type Status struct {
	UserID          string    `json:"userId,omitempty"`
	JobID           string    `json:"jobId,omitempty"`
	Status          string    `json:"status"`
	Scope           string    `json:"scope"`
	Reason          string    `json:"reason,omitempty"`
	RequestedAt     time.Time `json:"requestedAt,omitempty"`
	CompletedAt     time.Time `json:"completedAt,omitempty"`
	Error           string    `json:"error,omitempty"`
	Phase           string    `json:"phase,omitempty"`
	Attempts        int       `json:"attempts,omitempty"`
	BackupExpiresAt time.Time `json:"backupExpiresAt,omitempty"`
}

type Export struct {
	UserID               string                      `json:"userId"`
	ExportedAt           time.Time                   `json:"exportedAt"`
	Sessions             []map[string]any            `json:"sessions,omitempty"`
	AnonymousIdentities  []map[string]any            `json:"anonymousIdentities,omitempty"`
	ConversationTurns    []map[string]any            `json:"conversationTurns,omitempty"`
	AgentTraces          []map[string]any            `json:"agentTraces,omitempty"`
	RelationshipStates   []map[string]any            `json:"relationshipStates,omitempty"`
	RelationshipMemories []map[string]any            `json:"relationshipMemories,omitempty"`
	MatchStates          []map[string]any            `json:"matchStates,omitempty"`
	InteractionDecisions []map[string]any            `json:"interactionDecisions,omitempty"`
	PendingObservations  []map[string]any            `json:"pendingObservations,omitempty"`
	InteractionLedger    []map[string]any            `json:"interactionLedger,omitempty"`
	DeliveryLedger       []map[string]any            `json:"deliveryLedger,omitempty"`
	Data                 map[string][]map[string]any `json:"data,omitempty"`
}

type Store interface {
	Status(context.Context, string) (Status, error)
	StatusByJob(context.Context, string) (Status, error)
	Export(context.Context, string) (Export, error)
	RequestDeletion(context.Context, string, string) (Status, error)
	ProcessDeletion(context.Context, string) error
	CleanupExpired(context.Context) error
}

type Service struct {
	store        Store
	registry     *Registry
	participants []Participant
	remotePurge  func(context.Context, string) error
	barriers     sync.Map
	onDelete     func(string)
	wake         chan struct{}
}

type DeletionJob struct {
	Status
	LeaseID string
}

type jobStore interface {
	DueDeletions(context.Context, int) ([]DeletionJob, error)
	PurgeLocal(context.Context, string) error
	FinishDeletion(context.Context, DeletionJob) error
	RetryDeletion(context.Context, DeletionJob, string) error
}

func (s *Service) WithRegistry(registry *Registry) *Service { s.registry = registry; return s }

func (s *Service) RemoteMemoryRequired(configured bool) (bool, error) {
	if s.registry == nil {
		return configured, nil
	}
	if configured {
		if err := s.registry.MarkRemoteMemoryConfigured(); err != nil {
			return false, err
		}
	}
	manifest, err := s.registry.Manifest()
	if err != nil {
		return false, err
	}
	if manifest.RemoteMemoryProvenance == RemoteMemoryUnknown {
		return false, errors.New("remote memory history is unknown; mark remote configured or enable the adapter before processing deletion")
	}
	return configured || manifest.RemoteMemoryConfigured, nil
}
func (s *Service) WithParticipants(participants ...Participant) *Service {
	s.participants = append(s.participants, participants...)
	return s
}

func (s *Service) WithRemoteMemoryPurge(purge func(context.Context, string) error) *Service {
	s.remotePurge = purge
	return s
}

func (s *Service) remoteCompletionRequired() (bool, error) {
	if s.registry == nil {
		return s.remotePurge != nil, nil
	}
	manifest, err := s.registry.Manifest()
	if err != nil {
		return false, err
	}
	if manifest.RemoteMemoryProvenance == RemoteMemoryUnknown {
		return false, errors.New("deletion completion blocked: remote memory history is unknown")
	}
	if manifest.RemoteMemoryProvenance == RemoteMemoryConfigured && s.remotePurge == nil {
		return false, errors.New("deletion completion blocked: remote purge capability unavailable")
	}
	return manifest.RemoteMemoryProvenance == RemoteMemoryConfigured, nil
}
func (s *Service) OnDeletion(callback func(string)) *Service { s.onDelete = callback; return s }

type barrierContextKey struct{}
type barrierOwner struct {
	service *Service
	userID  string
}

func (s *Service) WithUser(ctx context.Context, userID string, operation func(context.Context) error) error {
	if owner, ok := ctx.Value(barrierContextKey{}).(barrierOwner); ok && owner.service == s && owner.userID == userID {
		return operation(ctx)
	}
	guarded := context.WithValue(ctx, barrierContextKey{}, barrierOwner{s, userID})
	if postgres, ok := s.store.(*PostgresStore); ok {
		return postgres.WithUser(guarded, userID, operation)
	}
	mutexValue, _ := s.barriers.LoadOrStore(userID, &sync.Mutex{})
	mutex := mutexValue.(*sync.Mutex)
	mutex.Lock()
	defer mutex.Unlock()
	if err := s.Check(ctx, userID); err != nil {
		return err
	}
	return operation(guarded)
}

func (s *Service) Check(ctx context.Context, userID string) error {
	status, err := s.store.Status(ctx, userID)
	if err != nil {
		return err
	}
	if status.Status == "completed" {
		return ErrDataDeleted
	}
	if status.Status != "active" {
		return ErrDeletionInProgress
	}
	return nil
}

var retentionDays atomic.Int64

func init() {
	retentionDays.Store(30)
}

func SetRetentionDays(days int) {
	if days > 0 {
		retentionDays.Store(int64(days))
	}
}

func NewService(store Store) *Service {
	return &Service{store: store, wake: make(chan struct{}, 1)}
}

func (s *Service) Status(ctx context.Context, userID string) (Status, error) {
	return s.store.Status(ctx, normalizeUserID(userID))
}

func (s *Service) StatusByJob(ctx context.Context, jobID string) (Status, error) {
	return s.store.StatusByJob(ctx, strings.TrimSpace(jobID))
}

func (s *Service) Export(ctx context.Context, userID string) (Export, error) {
	return s.store.Export(ctx, normalizeUserID(userID))
}

func (s *Service) RequestDeletion(ctx context.Context, userID, reason string) (Status, error) {
	userID = normalizeUserID(userID)
	if userID == "" {
		return Status{}, errors.New("user id required")
	}
	var result Status
	request := func(guarded context.Context) error {
		status, err := s.store.Status(guarded, userID)
		if err != nil {
			return err
		}
		if status.Status == "active" {
			status = Status{UserID: userID, JobID: NewJobID(), RequestedAt: time.Now().UTC(), Status: "pending", Scope: "all", Phase: "requested", Reason: "user_request"}
		}
		if s.registry != nil {
			if err := s.registry.Put(registryRecord(status)); err != nil {
				return err
			}
		}
		result, err = s.store.RequestDeletion(guarded, userID, "user_request")
		if err != nil {
			return err
		}
		if s.registry != nil {
			if err := s.registry.Put(registryRecord(result)); err != nil {
				return err
			}
		}
		return nil
	}
	var err error
	if postgres, ok := s.store.(*PostgresStore); ok {
		err = postgres.withExternalLock(ctx, userID, request)
	} else {
		mutexValue, _ := s.barriers.LoadOrStore(userID, &sync.Mutex{})
		mutex := mutexValue.(*sync.Mutex)
		mutex.Lock()
		err = request(ctx)
		mutex.Unlock()
	}
	if err == nil && s.onDelete != nil {
		s.onDelete(userID)
	}
	if err == nil {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	return result, err
}

func (s *Service) ProcessDeletion(ctx context.Context, userID string) error {
	userID = normalizeUserID(userID)
	if len(s.participants) == 0 && s.registry == nil && s.remotePurge == nil {
		return s.store.ProcessDeletion(ctx, userID)
	}
	return s.ProcessDue(ctx, 20)
}

func (s *Service) ProcessDue(ctx context.Context, limit int) error {
	if _, err := s.remoteCompletionRequired(); err != nil {
		return err
	}
	if s.registry != nil {
		if err := s.ReconcileRegistry(ctx); err != nil {
			return err
		}
	}
	jobs, ok := s.store.(jobStore)
	if !ok {
		return errors.New("durable deletion jobs unavailable")
	}
	pending, err := jobs.DueDeletions(ctx, 1)
	if err != nil {
		return err
	}
	var failures []error
	for _, job := range pending {
		err := func() error {
			jobCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
			defer cancel()
			if s.registry != nil {
				if err := s.registry.Put(registryRecord(job.Status)); err != nil {
					return err
				}
			}
			var participantErrors []error
			for _, participant := range s.participants {
				if err := participant.Purge(jobCtx, job.UserID); err != nil {
					participantErrors = append(participantErrors, errors.New("participant_unavailable"))
				}
			}
			if err := jobs.PurgeLocal(jobCtx, job.UserID); err != nil {
				participantErrors = append(participantErrors, err)
			}
			if len(participantErrors) > 0 {
				return errors.Join(participantErrors...)
			}
			required, err := s.remoteCompletionRequired()
			if err != nil {
				return err
			}
			if required {
				if err := s.remotePurge(jobCtx, job.UserID); err != nil {
					return errors.New("remote_participant_unavailable")
				}
			}
			stillRequired, err := s.remoteCompletionRequired()
			if err != nil {
				return err
			}
			if stillRequired && !required {
				return errors.New("deletion completion blocked: remote memory configuration changed during purge")
			}
			if s.registry != nil {
				completed := job.Status
				completed.Status = "completed"
				completed.Phase = "online_complete"
				completed.CompletedAt = time.Now().UTC()
				if err := s.registry.Put(registryRecord(completed)); err != nil {
					return err
				}
			}
			return jobs.FinishDeletion(jobCtx, job)
		}()
		if err != nil {
			retryContext, cancelRetry := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = jobs.RetryDeletion(retryContext, job, "cleanup_failed")
			cancelRetry()
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		_ = s.ProcessDue(ctx, 20)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

func (s *Service) ReconcileRegistry(ctx context.Context) error {
	if s.registry == nil {
		return errors.New("deletion registry unavailable")
	}
	manifest, err := s.registry.Manifest()
	if err != nil {
		return err
	}
	for _, record := range manifest.Records {
		status, err := s.store.Status(ctx, record.UserID)
		if err != nil {
			return err
		}
		if status.Status == "active" || status.Status == "" {
			_, err = s.store.RequestDeletion(ctx, record.UserID, "user_request")
			if err != nil {
				return err
			}
		} else if status.Status == "completed" && record.Status != "completed" {
			status.Phase = "online_complete"
			if err := s.registry.Put(registryRecord(status)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) RegistryHealth(context.Context) error {
	if s.registry == nil {
		return errors.New("deletion registry unavailable")
	}
	manifest, err := s.registry.Manifest()
	if err != nil {
		return err
	}
	if manifest.RemoteMemoryProvenance == RemoteMemoryUnknown {
		return errors.New("deletion registry remote memory history is unknown")
	}
	return nil
}

func (s *Service) CleanupExpired(ctx context.Context) error {
	return s.store.CleanupExpired(ctx)
}

func normalizeUserID(userID string) string {
	return strings.TrimSpace(userID)
}

func RetentionExpiry(now time.Time) time.Time {
	days := retentionDays.Load()
	if days <= 0 {
		days = 30
	}
	return now.Add(time.Duration(days) * 24 * time.Hour)
}

func NewJobID() string {
	buffer := make([]byte, 24)
	if _, err := rand.Read(buffer); err == nil {
		return "privacy:" + hex.EncodeToString(buffer)
	}
	return "privacy:" + hex.EncodeToString([]byte(time.Now().UTC().Format(time.RFC3339Nano)))
}
