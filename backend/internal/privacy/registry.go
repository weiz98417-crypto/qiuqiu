package privacy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type RegistryRecord struct {
	Version     int       `json:"version"`
	UserID      string    `json:"userId"`
	JobID       string    `json:"jobId,omitempty"`
	RequestedAt time.Time `json:"requestedAt"`
	Status      string    `json:"status"`
	Phase       string    `json:"phase,omitempty"`
	CompletedAt time.Time `json:"completedAt,omitempty"`
	ReasonCode  string    `json:"reasonCode"`
}

type RegistryManifest struct {
	Version                int              `json:"version"`
	Watermark              string           `json:"watermark"`
	Records                []RegistryRecord `json:"records"`
	RemoteMemoryConfigured bool             `json:"remoteMemoryConfigured"`
	RemoteMemoryProvenance string           `json:"remoteMemoryProvenance"`
}

const (
	RemoteMemoryUnknown         = "unknown"
	RemoteMemoryNeverConfigured = "never-configured"
	RemoteMemoryConfigured      = "configured"
)

func (registry *Registry) MarkRemoteMemoryConfigured() error {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if err := registry.checkAuthority(); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(registry.dir, ".remote-memory-never-configured")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := syncRegistryDirectory(registry.dir); err != nil {
		return err
	}
	path := filepath.Join(registry.dir, ".remote-memory-configured")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		_, err := registry.remoteMemoryProvenance()
		return err
	}
	if err != nil {
		return err
	}
	if _, err := file.WriteString("memobase-v1\n"); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return syncRegistryDirectory(registry.dir)
}

func (registry *Registry) remoteMemoryProvenance() (string, error) {
	marker, err := os.ReadFile(filepath.Join(registry.dir, ".remote-memory-configured"))
	if err == nil {
		if string(marker) != "memobase-v1\n" {
			return "", errors.New("deletion registry remote memory provenance unavailable")
		}
		return RemoteMemoryConfigured, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", errors.New("deletion registry remote memory provenance unavailable")
	}
	marker, err = os.ReadFile(filepath.Join(registry.dir, ".remote-memory-never-configured"))
	if errors.Is(err, os.ErrNotExist) {
		return RemoteMemoryUnknown, nil
	}
	if err != nil || string(marker) != "never-configured-v1\n" {
		return "", errors.New("deletion registry remote memory provenance unavailable")
	}
	return RemoteMemoryNeverConfigured, nil
}

func (registry *Registry) initializeNeverConfigured() error {
	path := filepath.Join(registry.dir, ".remote-memory-never-configured")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err := file.WriteString("never-configured-v1\n"); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(registry.dir, ".remote-memory-configured")); err == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncRegistryDirectory(registry.dir)
}

type Registry struct {
	dir string
	mu  sync.Mutex
}

func OpenRegistry(dir string) (*Registry, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("deletion registry directory required")
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(absolute, 0700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(absolute)
	if err != nil {
		return nil, err
	}
	if len(entries) != 0 {
		return OpenExistingRegistry(absolute)
	}
	markerPath := filepath.Join(absolute, ".registry-version")
	marker, markerErr := os.OpenFile(markerPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if markerErr == nil {
		if err := (&Registry{dir: absolute}).initializeNeverConfigured(); err != nil {
			marker.Close()
			return nil, err
		}
		if _, err := marker.WriteString("1\n"); err != nil {
			marker.Close()
			return nil, err
		}
		if err := marker.Sync(); err != nil {
			marker.Close()
			return nil, err
		}
		marker.Close()
		if err := syncRegistryDirectory(absolute); err != nil {
			return nil, err
		}
	} else if !errors.Is(markerErr, os.ErrExist) {
		return nil, markerErr
	}
	return OpenExistingRegistry(absolute)
}

func OpenExistingRegistry(dir string) (*Registry, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("deletion registry directory required")
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	registry := &Registry{dir: absolute}
	if _, err := registry.Manifest(); err != nil {
		return nil, err
	}
	return registry, nil
}

func (registry *Registry) Put(record RegistryRecord) error {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if err := registry.checkAuthority(); err != nil {
		return err
	}
	if record.UserID == "" || record.RequestedAt.IsZero() {
		return errors.New("invalid deletion record")
	}
	if record.Status == "completed" {
		provenance, err := registry.remoteMemoryProvenance()
		if err != nil {
			return err
		}
		if provenance == RemoteMemoryUnknown {
			return errors.New("deletion completion blocked: remote memory history is unknown")
		}
	}
	record.Version = 1
	record.JobID = ""
	record.Phase = ""
	record.ReasonCode = "user_request"
	digest := sha256.Sum256([]byte(record.UserID))
	path := filepath.Join(registry.dir, hex.EncodeToString(digest[:])+".json")
	if existing, err := os.ReadFile(path); err == nil {
		var previous RegistryRecord
		if err := json.Unmarshal(existing, &previous); err != nil {
			return err
		}
		if previous.UserID != record.UserID {
			return errors.New("deletion registry identity mismatch")
		}
		if previous.RequestedAt.Before(record.RequestedAt) {
			record.RequestedAt = previous.RequestedAt
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(registry.dir, ".deletion-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := file.Chmod(0600); err != nil {
		file.Close()
		return err
	}
	if _, err := file.Write(encoded); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	return syncRegistryDirectory(registry.dir)
}

func (registry *Registry) Manifest() (RegistryManifest, error) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if err := registry.checkAuthority(); err != nil {
		return RegistryManifest{}, err
	}
	provenance, err := registry.remoteMemoryProvenance()
	if err != nil {
		return RegistryManifest{}, err
	}
	entries, err := os.ReadDir(registry.dir)
	if err != nil {
		return RegistryManifest{}, err
	}
	records := []RegistryRecord{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		encoded, err := os.ReadFile(filepath.Join(registry.dir, entry.Name()))
		if err != nil {
			return RegistryManifest{}, err
		}
		var record RegistryRecord
		if err := json.Unmarshal(encoded, &record); err != nil {
			return RegistryManifest{}, fmt.Errorf("invalid deletion registry: %w", err)
		}
		if record.Version != 1 || record.UserID == "" || record.RequestedAt.IsZero() || (record.Status != "pending" && record.Status != "failed" && record.Status != "completed") {
			return RegistryManifest{}, errors.New("invalid deletion registry record")
		}
		records = append(records, record)
	}
	sort.Slice(records, func(left, right int) bool { return records[left].UserID < records[right].UserID })
	encoded, err := json.Marshal(records)
	if err != nil {
		return RegistryManifest{}, err
	}
	digest := sha256.Sum256(encoded)
	if provenance == RemoteMemoryConfigured {
		digest = sha256.Sum256(append([]byte("remote-memory:memobase-v1\n"), encoded...))
	} else if provenance == RemoteMemoryNeverConfigured {
		digest = sha256.Sum256(append([]byte("remote-memory:never-configured-v1\n"), encoded...))
	}
	return RegistryManifest{Version: 1, Watermark: hex.EncodeToString(digest[:]), Records: records, RemoteMemoryConfigured: provenance == RemoteMemoryConfigured, RemoteMemoryProvenance: provenance}, nil
}

func (registry *Registry) checkAuthority() error {
	marker, err := os.ReadFile(filepath.Join(registry.dir, ".registry-version"))
	if err != nil || string(marker) != "1\n" {
		return errors.New("deletion registry authority unavailable")
	}
	return nil
}

func registryRecord(status Status) RegistryRecord {
	return RegistryRecord{Version: 1, UserID: status.UserID, JobID: status.JobID, RequestedAt: status.RequestedAt, Status: status.Status, Phase: status.Phase, CompletedAt: status.CompletedAt, ReasonCode: "user_request"}
}
