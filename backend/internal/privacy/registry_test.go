package privacy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLegacyRemoteHistoryRemainsUnknownUntilConfiguredMigration(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, ".registry-version"), []byte("1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	registry, err := OpenRegistry(directory)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := registry.Manifest()
	if err != nil || manifest.RemoteMemoryProvenance != RemoteMemoryUnknown || manifest.RemoteMemoryConfigured {
		t.Fatalf("legacy registry was incorrectly declared local-only: manifest=%+v error=%v", manifest, err)
	}
	if _, err := os.Stat(filepath.Join(directory, ".remote-memory-never-configured")); !os.IsNotExist(err) {
		t.Fatalf("reopening a legacy registry created fresh deployment proof: %v", err)
	}
	store := NewMemoryStore()
	service := NewService(store).WithRegistry(registry)
	if required, err := service.RemoteMemoryRequired(false); err == nil || required {
		t.Fatalf("disabled legacy remote adapter did not block startup: required=%v error=%v", required, err)
	}
	requested, err := service.RequestDeletion(context.Background(), "usr_legacy_remote", "user_request")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.ProcessDue(context.Background(), 1); err == nil {
		t.Fatal("unknown remote history allowed deletion completion")
	}
	status, err := service.StatusByJob(context.Background(), requested.JobID)
	if err != nil || status.Status == "completed" || !status.CompletedAt.IsZero() {
		t.Fatalf("unknown history completed deletion: status=%+v error=%v", status, err)
	}
	if err := service.RegistryHealth(context.Background()); err == nil {
		t.Fatal("unknown history reported ready")
	}
	if err := registry.Put(RegistryRecord{UserID: requested.UserID, RequestedAt: requested.RequestedAt, Status: "completed"}); err == nil {
		t.Fatal("unknown remote history persisted completion")
	}
	if required, err := service.RemoteMemoryRequired(true); err != nil || !required {
		t.Fatalf("reconfiguration failed to strengthen remote history: required=%v error=%v", required, err)
	}
	after, err := registry.Manifest()
	if err != nil || after.RemoteMemoryProvenance != RemoteMemoryConfigured || after.Watermark == manifest.Watermark {
		t.Fatalf("configured migration did not change provenance: manifest=%+v error=%v", after, err)
	}
}

func TestNewRegistryNeverConfiguredProofCannotReturnAfterEnablingRemote(t *testing.T) {
	directory := t.TempDir()
	registry, err := OpenRegistry(directory)
	if err != nil {
		t.Fatal(err)
	}
	before, err := registry.Manifest()
	if err != nil || before.RemoteMemoryProvenance != RemoteMemoryNeverConfigured {
		t.Fatalf("fresh registry lacks initialization proof: manifest=%+v error=%v", before, err)
	}
	if err := registry.MarkRemoteMemoryConfigured(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(directory, ".remote-memory-never-configured")); !os.IsNotExist(err) {
		t.Fatalf("stale local-only proof survived configured migration: %v", err)
	}
	if err := os.Remove(filepath.Join(directory, ".remote-memory-configured")); err != nil {
		t.Fatal(err)
	}
	after, err := registry.Manifest()
	if err != nil || after.RemoteMemoryProvenance != RemoteMemoryUnknown || after.Watermark == before.Watermark {
		t.Fatalf("lost configured proof incorrectly fell back to local-only: manifest=%+v error=%v", after, err)
	}
}

func TestInitializationDoesNotPublishAuthorityBeforeProvenance(t *testing.T) {
	directory := t.TempDir()
	authority, err := os.OpenFile(filepath.Join(directory, ".registry-version"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()
	initializer := &Registry{dir: directory}
	concurrent := &Registry{dir: directory}
	if err := concurrent.MarkRemoteMemoryConfigured(); err == nil {
		t.Fatal("concurrent remote configuration accepted unpublished authority")
	}
	if err := initializer.initializeNeverConfigured(); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenExistingRegistry(directory); err == nil {
		t.Fatal("provenance file published registry before authority was durable")
	}
	if err := concurrent.MarkRemoteMemoryConfigured(); err == nil {
		t.Fatal("concurrent remote configuration accepted incomplete initialization")
	}
	if _, err := authority.WriteString("1\n"); err != nil {
		t.Fatal(err)
	}
	if err := authority.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := authority.Close(); err != nil {
		t.Fatal(err)
	}
	if err := syncRegistryDirectory(directory); err != nil {
		t.Fatal(err)
	}
	if err := concurrent.MarkRemoteMemoryConfigured(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(directory, ".remote-memory-never-configured")); !os.IsNotExist(err) {
		t.Fatalf("concurrent configuration retained local-only proof: %v", err)
	}
	if err := os.Remove(filepath.Join(directory, ".remote-memory-configured")); err != nil {
		t.Fatal(err)
	}
	manifest, err := initializer.Manifest()
	if err != nil || manifest.RemoteMemoryProvenance != RemoteMemoryUnknown {
		t.Fatalf("losing configured proof downgraded to local-only: manifest=%+v error=%v", manifest, err)
	}
}

func TestSharedRegistryConfigurationChangeRequiresLiveRemoteCapability(t *testing.T) {
	directory := t.TempDir()
	registry, err := OpenRegistry(directory)
	if err != nil {
		t.Fatal(err)
	}
	store := NewMemoryStore()
	disabled := NewService(store).WithRegistry(registry)
	if required, err := disabled.RemoteMemoryRequired(false); err != nil || required {
		t.Fatalf("new disabled service required=%v error=%v", required, err)
	}
	requested, err := disabled.RequestDeletion(context.Background(), "usr_shared_provenance", "user_request")
	if err != nil {
		t.Fatal(err)
	}
	otherRegistry, err := OpenExistingRegistry(directory)
	if err != nil {
		t.Fatal(err)
	}
	remoteCalls := 0
	enabled := NewService(store).WithRegistry(otherRegistry).WithRemoteMemoryPurge(func(context.Context, string) error { remoteCalls++; return nil })
	if required, err := enabled.RemoteMemoryRequired(true); err != nil || !required {
		t.Fatalf("new enabled service required=%v error=%v", required, err)
	}
	if err := disabled.ProcessDue(context.Background(), 1); err == nil {
		t.Fatal("old disabled service ignored another instance's remote configuration")
	}
	status, err := disabled.StatusByJob(context.Background(), requested.JobID)
	if err != nil || status.Status == "completed" {
		t.Fatalf("disabled service completed after remote enable: status=%+v error=%v", status, err)
	}
	if err := enabled.ProcessDue(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	status, err = enabled.StatusByJob(context.Background(), requested.JobID)
	if err != nil || status.Status != "completed" || remoteCalls != 1 {
		t.Fatalf("enabled service did not verify remote deletion: status=%+v calls=%d error=%v", status, remoteCalls, err)
	}
}

func TestRemoteConfigurationDuringPurgeCannotCompleteThroughDisabledAdapter(t *testing.T) {
	directory := t.TempDir()
	registry, err := OpenRegistry(directory)
	if err != nil {
		t.Fatal(err)
	}
	other, err := OpenExistingRegistry(directory)
	if err != nil {
		t.Fatal(err)
	}
	store := NewMemoryStore()
	remoteCalls := 0
	service := NewService(store).WithRegistry(registry).
		WithRemoteMemoryPurge(func(context.Context, string) error { remoteCalls++; return errors.New("adapter disabled") }).
		WithParticipants(Participant{Name: "local", Purge: func(context.Context, string) error { return other.MarkRemoteMemoryConfigured() }})
	requested, err := service.RequestDeletion(context.Background(), "usr_mid_purge_config", "user_request")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.ProcessDue(context.Background(), 1); err == nil {
		t.Fatal("configuration changed during local purge bypassed disabled adapter")
	}
	status, err := service.StatusByJob(context.Background(), requested.JobID)
	if err != nil || status.Status == "completed" || remoteCalls != 1 {
		t.Fatalf("mid-purge remote deletion status=%+v calls=%d error=%v", status, remoteCalls, err)
	}
}

func TestOpenExistingRegistryRefusesMissingAuthorityWithoutCreatingIt(t *testing.T) {
	for _, kind := range []string{"missing", "empty", "nonempty", "invalid_marker"} {
		t.Run(kind, func(t *testing.T) {
			directory := t.TempDir()
			if kind == "missing" {
				directory = filepath.Join(directory, "registry")
			}
			if kind == "nonempty" {
				if err := os.WriteFile(filepath.Join(directory, "deletion.json"), []byte(`{"userId":"usr_previous"}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			markerPath := filepath.Join(directory, ".registry-version")
			if kind == "invalid_marker" {
				if err := os.WriteFile(markerPath, []byte("2\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := OpenExistingRegistry(directory); err == nil {
				t.Fatal("registry without valid authority marker must be rejected")
			}
			if kind == "missing" {
				if _, err := os.Stat(directory); !os.IsNotExist(err) {
					t.Fatalf("strict open created the missing directory: %v", err)
				}
			}
			if kind == "invalid_marker" {
				marker, err := os.ReadFile(markerPath)
				if err != nil || string(marker) != "2\n" {
					t.Fatalf("strict open changed invalid marker: %q/%v", marker, err)
				}
			} else if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
				t.Fatalf("strict open created an authority marker: %v", err)
			}
		})
	}
}

func TestOpenExistingRegistryRetainsRecordsAndFailsWhenAuthorityDisappears(t *testing.T) {
	directory := t.TempDir()
	initialized, err := OpenRegistry(directory)
	if err != nil {
		t.Fatal(err)
	}
	if err := initialized.Put(RegistryRecord{UserID: "usr_strict", RequestedAt: time.Now().UTC(), Status: "completed"}); err != nil {
		t.Fatal(err)
	}
	before, err := initialized.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenExistingRegistry(directory)
	if err != nil {
		t.Fatal(err)
	}
	after, err := reopened.Manifest()
	if err != nil || after.Watermark != before.Watermark || len(after.Records) != 1 || after.Records[0].UserID != "usr_strict" {
		t.Fatalf("reopened manifest = %+v/%v", after, err)
	}
	markerPath := filepath.Join(directory, ".registry-version")
	if err := os.Remove(markerPath); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Manifest(); err == nil {
		t.Fatal("removed authority marker must invalidate an open registry")
	}
	if _, err := OpenRegistry(directory); err == nil {
		t.Fatal("nonempty registry with missing authority must not be reinitialized")
	}
	if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
		t.Fatalf("lost authority marker was recreated: %v", err)
	}
}

func TestRegistryPutRefusesMissingOrInvalidAuthority(t *testing.T) {
	for _, kind := range []string{"missing", "invalid"} {
		t.Run(kind, func(t *testing.T) {
			directory := t.TempDir()
			registry, err := OpenRegistry(directory)
			if err != nil {
				t.Fatal(err)
			}
			markerPath := filepath.Join(directory, ".registry-version")
			if kind == "missing" {
				if err := os.Remove(markerPath); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(markerPath, []byte("2\n"), 0600); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadDir(directory)
			if err != nil {
				t.Fatal(err)
			}
			if err := registry.Put(RegistryRecord{UserID: "usr_unavailable", RequestedAt: time.Now().UTC(), Status: "completed"}); err == nil {
				t.Fatal("registry must refuse writes after its authority is lost or invalidated")
			}
			after, err := os.ReadDir(directory)
			if err != nil || len(after) != len(before) {
				t.Fatalf("refused write changed registry files: before=%v after=%v err=%v", before, after, err)
			}
		})
	}
}

func TestRemoteConfigurationSurvivesDisableAndChangesRestoreWatermark(t *testing.T) {
	directory := t.TempDir()
	registry, err := OpenRegistry(directory)
	if err != nil {
		t.Fatal(err)
	}
	before, err := registry.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(NewMemoryStore()).WithRegistry(registry)
	if required, err := service.RemoteMemoryRequired(false); err != nil || required {
		t.Fatalf("never configured adapter required=%v error=%v", required, err)
	}
	if required, err := service.RemoteMemoryRequired(true); err != nil || !required {
		t.Fatalf("configured adapter required=%v error=%v", required, err)
	}
	after, err := registry.Manifest()
	if err != nil || !after.RemoteMemoryConfigured || after.Watermark == before.Watermark {
		t.Fatalf("configured provenance=%+v error=%v", after, err)
	}
	reopened, err := OpenExistingRegistry(directory)
	if err != nil {
		t.Fatal(err)
	}
	service = NewService(NewMemoryStore()).WithRegistry(reopened)
	if required, err := service.RemoteMemoryRequired(false); err != nil || !required {
		t.Fatalf("disabled prior remote adapter required=%v error=%v", required, err)
	}
	if required, err := service.RemoteMemoryRequired(true); err != nil || !required {
		t.Fatalf("repeated registration required=%v error=%v", required, err)
	}
	repeated, err := reopened.Manifest()
	if err != nil || repeated.Watermark != after.Watermark {
		t.Fatalf("idempotent provenance watermark=%+v error=%v", repeated, err)
	}
	if err := os.WriteFile(filepath.Join(directory, ".remote-memory-configured"), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RemoteMemoryRequired(false); err == nil {
		t.Fatal("damaged provenance must block deletion")
	}
}
