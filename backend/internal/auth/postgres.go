package auth

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct {
	pool *pgxpool.Pool
}

func OpenPostgresStore(ctx context.Context, databaseURL string) (*PostgresStore, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &PostgresStore{pool: pool}, nil
}

func (store *PostgresStore) Close() {
	if store != nil && store.pool != nil {
		store.pool.Close()
	}
}

func (store *PostgresStore) Create(ctx context.Context, record SessionRecord) error {
	return store.withActiveUser(ctx, record.UserID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
		INSERT INTO user_sessions (id, user_id, device_id, token_hash, scopes, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, record.SessionID, record.UserID, record.DeviceID, record.RefreshTokenHash, record.Scopes, record.CreatedAt, record.ExpiresAt)
		return err
	})
}

func (store *PostgresStore) CreateAnonymous(ctx context.Context, record SessionRecord) (SessionRecord, error) {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return SessionRecord{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "anonymous-device:"+record.DeviceID); err != nil {
		return SessionRecord{}, err
	}
	var existingUserID string
	var existingExpiresAt time.Time
	err = tx.QueryRow(ctx, `
		SELECT user_id, expires_at
		FROM anonymous_device_identities
		WHERE device_id = $1
	`, record.DeviceID).Scan(&existingUserID, &existingExpiresAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return SessionRecord{}, err
	}
	proposedUserID := record.UserID
	selectedUserID := proposedUserID
	if existingUserID != "" {
		status, statusErr := lockAndReadPrivacyStatus(ctx, tx, existingUserID)
		if statusErr != nil {
			return SessionRecord{}, statusErr
		}
		if status != "" && status != "completed" {
			return SessionRecord{}, ErrIdentityUnavailable
		}
		if status != "completed" && existingExpiresAt.After(record.CreatedAt) {
			selectedUserID = existingUserID
		}
	}
	if selectedUserID == proposedUserID {
		status, statusErr := lockAndReadPrivacyStatus(ctx, tx, proposedUserID)
		if statusErr != nil {
			return SessionRecord{}, statusErr
		}
		if status != "" {
			return SessionRecord{}, ErrIdentityUnavailable
		}
	}
	record.UserID = selectedUserID
	if existingUserID != "" && existingUserID != selectedUserID {
		if _, err := tx.Exec(ctx, `DELETE FROM anonymous_device_identities WHERE device_id = $1 AND user_id = $2`, record.DeviceID, existingUserID); err != nil {
			return SessionRecord{}, err
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO anonymous_device_identities (device_id, user_id, expires_at, updated_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (device_id) DO UPDATE SET
			user_id = EXCLUDED.user_id,
			expires_at = EXCLUDED.expires_at,
			updated_at = EXCLUDED.updated_at
	`, record.DeviceID, record.UserID, record.ExpiresAt, record.CreatedAt); err != nil {
		return SessionRecord{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO user_sessions (id, user_id, device_id, token_hash, scopes, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, record.SessionID, record.UserID, record.DeviceID, record.RefreshTokenHash, record.Scopes, record.CreatedAt, record.ExpiresAt); err != nil {
		return SessionRecord{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SessionRecord{}, err
	}
	return record, nil
}

func lockAndReadPrivacyStatus(ctx context.Context, tx pgx.Tx, userID string) (string, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('privacy:' || $1, 0))`, userID); err != nil {
		return "", err
	}
	var status string
	err := tx.QueryRow(ctx, `SELECT status FROM privacy_tombstones WHERE user_id = $1`, userID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return status, err
}

func (store *PostgresStore) Get(ctx context.Context, sessionID string) (SessionRecord, error) {
	var record SessionRecord
	var userID string
	if err := store.pool.QueryRow(ctx, `SELECT user_id FROM user_sessions WHERE id = $1`, sessionID).Scan(&userID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SessionRecord{}, ErrNotFound
		}
		return SessionRecord{}, err
	}
	err := store.withActiveUser(ctx, userID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
		SELECT id, user_id, device_id, token_hash, scopes, created_at, expires_at, revoked_at
		FROM user_sessions
		WHERE id = $1 AND user_id = $2
	`, sessionID, userID).Scan(
			&record.SessionID, &record.UserID, &record.DeviceID, &record.RefreshTokenHash,
			&record.Scopes, &record.CreatedAt, &record.ExpiresAt, &record.RevokedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return record, err
}

func (store *PostgresStore) Rotate(ctx context.Context, sessionID string, currentHash, refreshHash []byte, expiresAt time.Time) error {
	record, err := store.Get(ctx, sessionID)
	if err != nil {
		return err
	}
	return store.withActiveUser(ctx, record.UserID, func(tx pgx.Tx) error {
		result, err := tx.Exec(ctx, `
		UPDATE user_sessions
		SET token_hash = $3, expires_at = $4
		WHERE id = $1 AND token_hash = $2 AND revoked_at IS NULL
	`, sessionID, currentHash, refreshHash, expiresAt)
		if err != nil {
			return err
		}
		if result.RowsAffected() == 0 {
			return ErrInvalidToken
		}
		return nil
	})
}

func (store *PostgresStore) Revoke(ctx context.Context, sessionID string) error {
	result, err := store.pool.Exec(ctx, `
		UPDATE user_sessions
		SET revoked_at = COALESCE(revoked_at, now())
		WHERE id = $1
	`, sessionID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CreateCredential 绑定登录凭证（ADR-0020）。identifier 唯一约束冲突
// （23505）映射为 ErrCredentialExists——Login 的注册竞态据此归并到验证
// 路径。
func (store *PostgresStore) CreateCredential(ctx context.Context, credential Credential) error {
	return store.withActiveUser(ctx, credential.UserID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
		INSERT INTO user_credentials (user_id, identifier, password_hash, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5)
	`, credential.UserID, credential.Identifier, credential.PasswordHash, credential.CreatedAt, credential.UpdatedAt)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return ErrCredentialExists
			}
			return err
		}
		return nil
	})
}

func (store *PostgresStore) FindCredential(ctx context.Context, identifier string) (Credential, error) {
	var credential Credential
	var userID string
	if err := store.pool.QueryRow(ctx, `SELECT user_id FROM user_credentials WHERE identifier = $1`, identifier).Scan(&userID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Credential{}, ErrNotFound
		}
		return Credential{}, err
	}
	err := store.withActiveUser(ctx, userID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
		SELECT user_id, identifier, password_hash, created_at, updated_at
		FROM user_credentials
		WHERE identifier = $1 AND user_id = $2
	`, identifier, userID).Scan(&credential.UserID, &credential.Identifier, &credential.PasswordHash, &credential.CreatedAt, &credential.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return credential, err
}

func (store *PostgresStore) withActiveUser(ctx context.Context, userID string, operation func(pgx.Tx) error) error {
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	status, err := lockAndReadPrivacyStatus(ctx, tx, userID)
	if err != nil {
		return err
	}
	if status != "" {
		return ErrRevoked
	}
	if err := operation(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
