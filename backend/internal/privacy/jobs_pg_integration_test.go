package privacy

import (
	"context"
	"errors"
	"net/url"
	"os"
	"testing"
	"time"

	"qiuqiu/internal/matchstate"
)

func TestPostgresLifecycleBarrierWithSingleBusinessConnection(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	migrations, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	parsed, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("pool_max_conns", "1")
	parsed.RawQuery = query.Encode()
	store, err := OpenPostgresStore(ctx, parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	userID := "usr_single_connection_" + NewJobID()
	defer store.pool.Exec(context.Background(), `DELETE FROM privacy_tombstones WHERE user_id=$1`, userID)
	service := NewService(store)

	t.Run("guarded operation can query business pool", func(t *testing.T) {
		operationCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if err := service.WithUser(operationCtx, userID, func(guarded context.Context) error {
			status, err := store.Status(guarded, userID)
			if err == nil && status.Status != "active" {
				return errors.New("unexpected lifecycle status")
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("deletion request can transact while locked", func(t *testing.T) {
		operationCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		status, err := service.RequestDeletion(operationCtx, userID, "user_request")
		if err != nil || status.Status != "pending" {
			t.Fatalf("request status=%+v err=%v", status, err)
		}
	})

	if err := service.WithUser(ctx, userID, func(context.Context) error {
		t.Error("deleted user entered guarded operation")
		return nil
	}); !errors.Is(err, ErrDeletionInProgress) {
		t.Fatalf("guard error=%v", err)
	}
}
