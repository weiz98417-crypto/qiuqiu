package auth

import (
	"context"
	"errors"
	"testing"

	"qiuqiu/internal/privacy"
)

func TestLoginNeverRegistersMissingCredential(t *testing.T) {
	manager := newLoginTestManager(t)
	anonymous := mustAnonymous(t, manager, "dev_missing")
	if _, err := manager.Login(context.Background(), anonymous.Claims, "missing@example.com", "password123"); !errors.Is(err, ErrInvalidLogin) {
		t.Fatalf("Login missing credential = %v, want ErrInvalidLogin", err)
	}
	if _, err := manager.store.FindCredential(context.Background(), "missing@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing login created credential: %v", err)
	}
}

func TestExplicitRegistrationAndDeletionNeverRestoreOldIdentity(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	manager, err := NewManager(store, "test-session-signing-key-0123456789")
	if err != nil {
		t.Fatal(err)
	}
	anonymous := mustAnonymous(t, manager, "dev_deleted")
	registered, err := manager.Register(ctx, anonymous.Claims, "fan@example.com", "password123")
	if err != nil || registered.Claims.Subject != anonymous.Claims.Subject {
		t.Fatalf("Register = %+v, %v", registered.Claims, err)
	}
	if _, err := manager.Register(ctx, anonymous.Claims, "fan@example.com", "password123"); !errors.Is(err, ErrCredentialExists) {
		t.Fatalf("duplicate Register = %v", err)
	}
	if err := store.PurgeUser(ctx, anonymous.Claims.Subject); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Authenticate(ctx, registered.AccessToken); err == nil {
		t.Fatal("deleted session still authenticates")
	}
	if _, err := manager.Refresh(ctx, registered.RefreshToken); err == nil {
		t.Fatal("deleted session still refreshes")
	}
	fresh := mustAnonymous(t, manager, "dev_deleted")
	if fresh.Claims.Subject == anonymous.Claims.Subject {
		t.Fatal("deleted device restored old identity")
	}
	if _, err := manager.Login(ctx, fresh.Claims, "fan@example.com", "password123"); !errors.Is(err, ErrInvalidLogin) {
		t.Fatalf("old credential Login = %v", err)
	}
	reregistered, err := manager.Register(ctx, fresh.Claims, "fan@example.com", "password123")
	if err != nil || reregistered.Claims.Subject != fresh.Claims.Subject {
		t.Fatalf("explicit re-registration = %+v, %v", reregistered.Claims, err)
	}
}

func TestMemoryIdentityGuardBlocksPendingReadsAndWrites(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	manager, err := NewManager(store, "test-session-signing-key-0123456789")
	if err != nil {
		t.Fatal(err)
	}
	active := mustAnonymous(t, manager, "dev_pending")
	store.WithLifecycleGuard(func(_ context.Context, userID string) error {
		if userID == active.Claims.Subject {
			return privacy.ErrDeletionInProgress
		}
		return nil
	})
	if _, err := manager.Authenticate(ctx, active.AccessToken); !errors.Is(err, ErrRevoked) {
		t.Fatalf("pending Authenticate = %v", err)
	}
	if _, err := manager.Refresh(ctx, active.RefreshToken); !errors.Is(err, ErrRevoked) {
		t.Fatalf("pending Refresh = %v", err)
	}
	if _, err := manager.IssueAnonymous(ctx, "dev_pending"); !errors.Is(err, ErrIdentityUnavailable) {
		t.Fatalf("pending IssueAnonymous = %v", err)
	}
	if _, err := manager.Register(ctx, active.Claims, "pending@example.com", "password123"); !errors.Is(err, ErrRevoked) {
		t.Fatalf("pending Register = %v", err)
	}
}
