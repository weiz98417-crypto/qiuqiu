package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/memory"
	"qiuqiu/internal/privacy"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	if err := execute(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func execute(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: privacyctl init|mark-remote-configured|export|replay|verify")
	}
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	registryDirectory := flags.String("registry", os.Getenv("QIUQIU_DELETION_REGISTRY_DIR"), "deletion registry directory")
	databaseURL := flags.String("database-url", os.Getenv("DATABASE_URL"), "isolated PostgreSQL URL")
	outputPath := flags.String("out", "-", "output JSON path")
	remoteMode := flags.String("remote-mode", "unverified", "unverified, never-configured, or memobase-fenced")
	remoteURL := flags.String("memobase-url", os.Getenv("MEMOBASE_URL"), "isolated Memobase URL for fenced replay")
	remoteToken := flags.String("memobase-token", os.Getenv("MEMOBASE_TOKEN"), "isolated Memobase access token")
	remoteTimeout := flags.Duration("remote-timeout", 90*time.Second, "maximum duration of each remote deletion request")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if *registryDirectory == "" {
		return errors.New("--registry or QIUQIU_DELETION_REGISTRY_DIR is required")
	}
	if command == "init" {
		_, err := privacy.OpenRegistry(*registryDirectory)
		return err
	}
	registry, err := privacy.OpenExistingRegistry(*registryDirectory)
	if err != nil {
		return err
	}
	switch command {
	case "mark-remote-configured":
		return registry.MarkRemoteMemoryConfigured()
	case "export":
		manifest, manifestErr := registry.Manifest()
		if manifestErr != nil {
			return manifestErr
		}
		return writeJSON(*outputPath, manifest)
	case "replay":
		if *databaseURL == "" {
			return errors.New("--database-url or DATABASE_URL is required")
		}
		remote, remoteErr := restoreRemote(*remoteMode, *remoteURL, *remoteToken, *remoteTimeout)
		if remoteErr != nil {
			return remoteErr
		}
		return replayConfigured(context.Background(), registry, *databaseURL, *remoteMode, "migrations", remote)
	case "verify":
		if *databaseURL == "" {
			return errors.New("--database-url or DATABASE_URL is required")
		}
		remote, remoteErr := restoreRemote(*remoteMode, *remoteURL, *remoteToken, *remoteTimeout)
		if remoteErr != nil {
			return remoteErr
		}
		return verifyConfigured(context.Background(), registry, *databaseURL, *remoteMode, remote)
	default:
		return fmt.Errorf("unknown command %q", command)
	}
}

type remoteMemory interface {
	DeleteUser(context.Context, string) error
	VerifyUserDeletion(context.Context, string) error
}

func restoreRemote(mode, endpoint, token string, timeout time.Duration) (remoteMemory, error) {
	switch mode {
	case "unverified", "never-configured":
		return nil, nil
	case "memobase-fenced":
		if timeout <= 0 {
			return nil, errors.New("--remote-timeout must be positive")
		}
		adapter := memory.NewMemobase(memory.MemobaseConfig{BaseURL: endpoint, Token: token, Timeout: timeout, DeletionTimeout: timeout})
		if !adapter.Configured() {
			return nil, errors.New("memobase-fenced requires --memobase-url and --memobase-token, or MEMOBASE_URL and MEMOBASE_TOKEN")
		}
		return adapter, nil
	default:
		return nil, errors.New("--remote-mode must be unverified, never-configured, or memobase-fenced")
	}
}

func replay(ctx context.Context, registry *privacy.Registry, databaseURL, remoteMode string) error {
	return replayWithMigrations(ctx, registry, databaseURL, remoteMode, "migrations")
}

func replayWithMigrations(ctx context.Context, registry *privacy.Registry, databaseURL, remoteMode, migrationsDir string) error {
	remote, err := restoreRemote(remoteMode, os.Getenv("MEMOBASE_URL"), os.Getenv("MEMOBASE_TOKEN"), 90*time.Second)
	if err != nil {
		return err
	}
	return replayConfigured(ctx, registry, databaseURL, remoteMode, migrationsDir, remote)
}

func replayConfigured(ctx context.Context, registry *privacy.Registry, databaseURL, remoteMode, migrationsDir string, remote remoteMemory) error {
	manifest, err := registry.Manifest()
	if err != nil {
		return err
	}
	if err := validateRestoreProvenance(manifest, remoteMode); err != nil {
		return err
	}
	migrations, err := matchstate.OpenPostgresStore(ctx, databaseURL, migrationsDir)
	if err != nil {
		return err
	}
	migrations.Close()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	store, err := privacy.OpenPostgresStore(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer store.Close()
	for _, record := range manifest.Records {
		if record.Status != "completed" && record.Status != "pending" && record.Status != "failed" {
			return fmt.Errorf("unsupported registry status for %s", record.UserID)
		}
		if err := restoreTombstone(ctx, pool, record); err != nil {
			return err
		}
		if err := store.PurgeLocal(ctx, record.UserID); err != nil && !errors.Is(err, privacy.ErrNotFound) {
			return fmt.Errorf("purge %s: %w", record.UserID, err)
		}
		if remoteMode == "memobase-fenced" {
			if remote == nil {
				return errors.New("restore remote purge adapter unavailable")
			}
			if err := remote.DeleteUser(ctx, record.UserID); err != nil {
				return fmt.Errorf("restore remote purge for %s: %w", record.UserID, err)
			}
			if _, err := pool.Exec(ctx, `UPDATE privacy_tombstones SET status='completed', phase='restore_remote_verified', completed_at=now(), error='' WHERE user_id=$1`, record.UserID); err != nil {
				return err
			}
		}
		if remoteMode == "never-configured" {
			if _, err := pool.Exec(ctx, `UPDATE privacy_tombstones SET status='completed', phase='restore_local_verified', completed_at=now(), error='' WHERE user_id=$1`, record.UserID); err != nil {
				return err
			}
		}
	}
	if err := verifyWatermark(registry, manifest.Watermark); err != nil {
		return err
	}
	return verifyConfigured(ctx, registry, databaseURL, remoteMode, remote)
}

func restoreTombstone(ctx context.Context, pool *pgxpool.Pool, record privacy.RegistryRecord) error {
	jobID := privacy.NewJobID()
	_, err := pool.Exec(ctx, `
		INSERT INTO privacy_tombstones (user_id, job_id, status, scope, reason, requested_at, completed_at, error, phase, attempts, next_attempt_at, lease_id, lease_until, updated_at)
		VALUES ($1, NULLIF($2,''), 'pending', 'all', 'restore_replay', $3, NULL, 'remote_purge_required', 'restore_remote_pending', 0, now(), '', NULL, now())
		ON CONFLICT (user_id) DO UPDATE SET status='pending', phase='restore_remote_pending', completed_at=NULL, error='remote_purge_required', updated_at=now()
	`, record.UserID, jobID, record.RequestedAt)
	return err
}

func verify(ctx context.Context, registry *privacy.Registry, databaseURL, remoteMode string) error {
	remote, err := restoreRemote(remoteMode, os.Getenv("MEMOBASE_URL"), os.Getenv("MEMOBASE_TOKEN"), 90*time.Second)
	if err != nil {
		return err
	}
	return verifyConfigured(ctx, registry, databaseURL, remoteMode, remote)
}

func verifyConfigured(ctx context.Context, registry *privacy.Registry, databaseURL, remoteMode string, remote remoteMemory) error {
	manifest, err := registry.Manifest()
	if err != nil {
		return err
	}
	if err := validateRestoreProvenance(manifest, remoteMode); err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	for _, record := range manifest.Records {
		var status, phase string
		if err := pool.QueryRow(ctx, `SELECT status, phase FROM privacy_tombstones WHERE user_id=$1`, record.UserID).Scan(&status, &phase); err != nil {
			return err
		}
		expectedPhase := "restore_local_verified"
		if remoteMode == "memobase-fenced" {
			expectedPhase = "restore_remote_verified"
		}
		if status != "completed" || phase != expectedPhase {
			return fmt.Errorf("restore verification blocked for %s: remote purge evidence is required", record.UserID)
		}
		for _, table := range privacy.UserDataTables() {
			var exists bool
			if err := pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				continue
			}
			var count int64
			if err := pool.QueryRow(ctx, fmt.Sprintf(`SELECT count(*) FROM %s WHERE user_id=$1`, pgx.Identifier{table}.Sanitize()), record.UserID).Scan(&count); err != nil {
				return err
			}
			if count != 0 {
				return fmt.Errorf("restore verification blocked: %s has deleted-user data", table)
			}
		}
		if remoteMode == "memobase-fenced" {
			if remote == nil {
				return errors.New("restore remote purge adapter unavailable")
			}
			if err := remote.VerifyUserDeletion(ctx, record.UserID); err != nil {
				return fmt.Errorf("restore remote verification for %s: %w", record.UserID, err)
			}
		}
	}
	if remoteMode != "never-configured" && remoteMode != "memobase-fenced" {
		return errors.New("restore verification blocked: remote purge evidence is required; no user data may be released")
	}
	if err := verifyWatermark(registry, manifest.Watermark); err != nil {
		return err
	}
	return writeJSON("-", map[string]interface{}{"status": "verified", "watermark": manifest.Watermark, "records": len(manifest.Records), "remoteMode": remoteMode, "verifiedAt": time.Now().UTC()})
}

func validateRestoreProvenance(manifest privacy.RegistryManifest, remoteMode string) error {
	if remoteMode == "never-configured" && manifest.RemoteMemoryProvenance != privacy.RemoteMemoryNeverConfigured {
		return errors.New("restore verification blocked: deletion registry does not prove remote memory was never configured")
	}
	if remoteMode == "memobase-fenced" && manifest.RemoteMemoryProvenance != privacy.RemoteMemoryConfigured {
		return errors.New("restore verification blocked: mark-remote-configured must establish remote memory provenance before replay")
	}
	return nil
}

func verifyWatermark(registry *privacy.Registry, expected string) error {
	current, err := registry.Manifest()
	if err != nil {
		return err
	}
	if current.Watermark != expected {
		return errors.New("restore remains isolated: deletion registry changed during verification; replay is required")
	}
	return nil
}

func writeJSON(path string, value interface{}) error {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	if path == "-" {
		_, err = os.Stdout.Write(encoded)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".privacyctl-*")
	if err != nil {
		return err
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if _, err := temporary.Write(encoded); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryName, path)
}
