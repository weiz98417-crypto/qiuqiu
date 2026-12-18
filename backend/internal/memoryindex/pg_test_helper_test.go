package memoryindex

import (
	"context"
	"os"

	"qiuqiu/internal/matchstate"
)

func testDatabaseURL() string {
	return os.Getenv("DATABASE_URL")
}

func ensureTestMigrations(ctx context.Context, databaseURL string) error {
	store, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		return err
	}
	store.Close()
	return nil
}
