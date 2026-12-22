package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrEmailTaken    = errors.New("email already registered")
	ErrSetupRequired = errors.New("valid setup token required for the first admin")
)

// setupLockKey serializes registrations so exactly one account can become the first admin.
const setupLockKey int64 = 0x6561695f7365

type User struct {
	ID           uuid.UUID `json:"id"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	IsAdmin      bool      `json:"is_admin"`
	CreatedAt    time.Time `json:"created_at"`
}

type Session struct {
	TokenHash  []byte
	UserID     uuid.UUID
	ExpiresAt  time.Time
	RevokedAt  *time.Time
	LastSeenAt time.Time
}

// CreateUser inserts a normalized-email user. The first account becomes the admin, which requires
// setupAllowed; the check and insert are serialized so two racing requests cannot both win.
func (d *DB) CreateUser(ctx context.Context, email, passwordHash string, setupAllowed bool) (User, error) {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return User{}, fmt.Errorf("begin create user: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, setupLockKey); err != nil {
		return User{}, fmt.Errorf("lock registration: %w", err)
	}
	var isAdmin bool
	if err := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM users)`).Scan(&isAdmin); err != nil {
		return User{}, fmt.Errorf("check first user: %w", err)
	}
	if isAdmin && !setupAllowed {
		return User{}, ErrSetupRequired
	}

	u := User{
		ID:           newUUIDv7(),
		Email:        strings.ToLower(strings.TrimSpace(email)),
		PasswordHash: passwordHash,
		IsAdmin:      isAdmin,
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO users (id, email, password_hash, is_admin)
		VALUES ($1, $2, $3, $4)
		RETURNING created_at
	`, u.ID, u.Email, u.PasswordHash, u.IsAdmin).Scan(&u.CreatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return User{}, ErrEmailTaken
	}
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, fmt.Errorf("commit create user: %w", err)
	}
	return u, nil
}

// GetUserByEmail fetches a user by normalized email.
func (d *DB) GetUserByEmail(ctx context.Context, email string) (User, error) {
	var u User
	err := d.Pool.QueryRow(ctx, `
		SELECT id, email, password_hash, is_admin, created_at
		  FROM users
		 WHERE LOWER(email) = LOWER($1)
	`, strings.TrimSpace(email)).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.IsAdmin, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("get user by email: %w", err)
	}
	return u, nil
}

// GetUser fetches a user by id.
func (d *DB) GetUser(ctx context.Context, id uuid.UUID) (User, error) {
	var u User
	err := d.Pool.QueryRow(ctx, `SELECT id, email, password_hash, is_admin, created_at FROM users WHERE id = $1`, id).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.IsAdmin, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("get user: %w", err)
	}
	return u, nil
}

// CreateSession stores a SHA-256 hashed session token with an explicit expiry.
func (d *DB) CreateSession(ctx context.Context, tokenHash []byte, userID uuid.UUID, expiresAt time.Time) error {
	_, err := d.Pool.Exec(ctx, `
		INSERT INTO sessions (token_hash, user_id, expires_at)
		VALUES ($1, $2, $3)
	`, tokenHash, userID, expiresAt)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// GetSessionUser validates an active, non-revoked, non-expired session and returns its User.
func (d *DB) GetSessionUser(ctx context.Context, tokenHash []byte) (User, error) {
	var u User
	err := d.Pool.QueryRow(ctx, `
		SELECT u.id, u.email, u.password_hash, u.is_admin, u.created_at
		  FROM sessions s
		  JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = $1
		   AND s.revoked_at IS NULL
		   AND s.expires_at > now()
	`, tokenHash).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.IsAdmin, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("get session user: %w", err)
	}
	return u, nil
}

// RevokeSession marks a session revoked in PostgreSQL (authoritative revocation).
func (d *DB) RevokeSession(ctx context.Context, tokenHash []byte) error {
	_, err := d.Pool.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE token_hash = $1`, tokenHash)
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return nil
}

// RevokeOtherSessions signs the user out everywhere except the session identified by keep.
func (d *DB) RevokeOtherSessions(ctx context.Context, userID uuid.UUID, keep []byte) (int64, error) {
	tag, err := d.Pool.Exec(ctx, `
		UPDATE sessions SET revoked_at = now()
		 WHERE user_id = $1 AND token_hash <> $2 AND revoked_at IS NULL AND expires_at > now()
	`, userID, keep)
	if err != nil {
		return 0, fmt.Errorf("revoke other sessions: %w", err)
	}
	return tag.RowsAffected(), nil
}

// ChangePassword replaces the password, and revokes every other session and outstanding reset link in
// the same transaction. It returns ErrNotFound if oldHash is no longer the current password hash.
func (d *DB) ChangePassword(ctx context.Context, userID uuid.UUID, oldHash, newHash string, keep []byte) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin change password: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `UPDATE users SET password_hash = $3 WHERE id = $1 AND password_hash = $2`, userID, oldHash, newHash)
	if err != nil {
		return fmt.Errorf("change password: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND token_hash <> $2 AND revoked_at IS NULL`, userID, keep); err != nil {
		return fmt.Errorf("revoke other sessions: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE password_resets SET used_at = now() WHERE user_id = $1 AND used_at IS NULL`, userID); err != nil {
		return fmt.Errorf("revoke reset links: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM auth_challenges WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("end pending sign-ins: %w", err)
	}
	return tx.Commit(ctx)
}

// PurgeExpiredAuth deletes sessions and reset tokens that can no longer be used.
func (d *DB) PurgeExpiredAuth(ctx context.Context) error {
	if _, err := d.Pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at < now() OR revoked_at < now()`); err != nil {
		return fmt.Errorf("purge sessions: %w", err)
	}
	if _, err := d.Pool.Exec(ctx, `DELETE FROM password_resets WHERE expires_at < now() OR used_at < now()`); err != nil {
		return fmt.Errorf("purge password resets: %w", err)
	}
	if _, err := d.Pool.Exec(ctx, `DELETE FROM auth_challenges WHERE expires_at < now()`); err != nil {
		return fmt.Errorf("purge auth challenges: %w", err)
	}
	return nil
}

// CreatePasswordReset stores a single-use hashed reset token with expiry.
func (d *DB) CreatePasswordReset(ctx context.Context, tokenHash []byte, userID uuid.UUID, expiresAt time.Time) error {
	_, err := d.Pool.Exec(ctx, `
		INSERT INTO password_resets (token_hash, user_id, expires_at)
		VALUES ($1, $2, $3)
	`, tokenHash, userID, expiresAt)
	if err != nil {
		return fmt.Errorf("create password reset: %w", err)
	}
	return nil
}

// ConsumePasswordReset atomically consumes a reset token, updates the password hash, and revokes all
// user sessions and every other outstanding reset link.
func (d *DB) ConsumePasswordReset(ctx context.Context, tokenHash []byte, newPasswordHash string) (uuid.UUID, error) {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("begin reset password: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var userID uuid.UUID
	err = tx.QueryRow(ctx, `
		UPDATE password_resets
		   SET used_at = now()
		 WHERE token_hash = $1
		   AND used_at IS NULL
		   AND expires_at > now()
		 RETURNING user_id
	`, tokenHash).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("consume reset token: %w", err)
	}

	if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $1 WHERE id = $2`, newPasswordHash, userID); err != nil {
		return uuid.Nil, fmt.Errorf("update user password: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE password_resets SET used_at = now() WHERE user_id = $1 AND used_at IS NULL`, userID); err != nil {
		return uuid.Nil, fmt.Errorf("revoke other reset links: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, userID); err != nil {
		return uuid.Nil, fmt.Errorf("revoke user sessions: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM auth_challenges WHERE user_id = $1`, userID); err != nil {
		return uuid.Nil, fmt.Errorf("end pending sign-ins: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("commit password reset: %w", err)
	}
	return userID, nil
}
