package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Purposes of a challenge.
const (
	ChallengeLogin           = "login"
	ChallengePasskeyLogin    = "passkey_login"
	ChallengePasskeyRegister = "passkey_register"
)

const (
	maxChallengeAttempts = 5
	maxFailedCodes       = 10
	codeLockout          = 15 * time.Minute
	maxPasskeys          = 10
)

var (
	ErrCodeLocked      = errors.New("too many wrong codes, try again in 15 minutes")
	ErrTooManyPasskeys = errors.New("an account can have up to 10 passkeys")
	ErrPasskeyExists   = errors.New("this passkey is already registered")
)

// Passkey is one registered WebAuthn credential.
type Passkey struct {
	ID           uuid.UUID  `json:"id"`
	Name         string     `json:"name"`
	CreatedAt    time.Time  `json:"created_at"`
	LastUsedAt   *time.Time `json:"last_used_at"`
	UserID       uuid.UUID  `json:"-"`
	CredentialID []byte     `json:"-"`
	PublicKey    []byte     `json:"-"`
	SignCount    uint32     `json:"-"`
}

// MFA is the second-step setup of an account.
type MFA struct {
	TOTP         bool      `json:"totp"`
	Passkeys     []Passkey `json:"passkeys"`
	RecoveryLeft int       `json:"recovery_left"`
}

// Enabled reports whether a password alone is not enough to sign in.
func (m MFA) Enabled() bool { return m.TOTP || len(m.Passkeys) > 0 }

// TOTP is a sealed authenticator secret.
type TOTP struct {
	Nonce, Secret []byte
	Confirmed     bool
	LastStep      int64
}

// Challenge is the server's side of a pending step.
type Challenge struct {
	UserID    *uuid.UUID
	Challenge []byte
}

// GetMFA loads the second-step setup of a user.
func (d *DB) GetMFA(ctx context.Context, userID uuid.UUID) (MFA, error) {
	m := MFA{Passkeys: []Passkey{}}
	err := d.Pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM user_mfa WHERE user_id = $1 AND totp_confirmed_at IS NOT NULL),
		       (SELECT count(*) FROM mfa_recovery_codes WHERE user_id = $1)
	`, userID).Scan(&m.TOTP, &m.RecoveryLeft)
	if err != nil {
		return m, fmt.Errorf("get mfa: %w", err)
	}
	rows, err := d.Pool.Query(ctx, `
		SELECT id, name, created_at, last_used_at, user_id, credential_id, public_key, sign_count
		  FROM passkeys WHERE user_id = $1 ORDER BY created_at
	`, userID)
	if err != nil {
		return m, fmt.Errorf("list passkeys: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		p, err := scanPasskey(rows)
		if err != nil {
			return m, fmt.Errorf("scan passkey: %w", err)
		}
		m.Passkeys = append(m.Passkeys, p)
	}
	return m, rows.Err()
}

func scanPasskey(row pgx.Row) (Passkey, error) {
	var p Passkey
	var count int64
	err := row.Scan(&p.ID, &p.Name, &p.CreatedAt, &p.LastUsedAt, &p.UserID, &p.CredentialID, &p.PublicKey, &count)
	p.SignCount = uint32(count)
	return p, err
}

// SetPendingTOTP stores a new secret that does not count until ConfirmTOTP. It returns ErrNotFound when
// a confirmed secret exists, which must be removed first.
func (d *DB) SetPendingTOTP(ctx context.Context, userID uuid.UUID, nonce, secret []byte) error {
	tag, err := d.Pool.Exec(ctx, `
		INSERT INTO user_mfa (user_id, totp_nonce, totp_secret) VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE SET totp_nonce = $2, totp_secret = $3, totp_last_step = 0
		 WHERE user_mfa.totp_confirmed_at IS NULL
	`, userID, nonce, secret)
	if err != nil {
		return fmt.Errorf("store totp: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// GetTOTP loads the sealed secret. It returns ErrCodeLocked after too many wrong codes.
func (d *DB) GetTOTP(ctx context.Context, userID uuid.UUID) (TOTP, error) {
	var t TOTP
	var locked bool
	err := d.Pool.QueryRow(ctx, `
		SELECT totp_nonce, totp_secret, totp_confirmed_at IS NOT NULL, totp_last_step, COALESCE(locked_until > now(), false)
		  FROM user_mfa WHERE user_id = $1
	`, userID).Scan(&t.Nonce, &t.Secret, &t.Confirmed, &t.LastStep, &locked)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return t, ErrNotFound
	case err != nil:
		return t, fmt.Errorf("get totp: %w", err)
	case locked:
		return t, ErrCodeLocked
	case len(t.Secret) == 0:
		return t, ErrNotFound
	}
	return t, nil
}

// UseTOTPStep marks a time step as used. It returns ErrNotFound when another request used it first.
func (d *DB) UseTOTPStep(ctx context.Context, userID uuid.UUID, step int64) error {
	tag, err := d.Pool.Exec(ctx, `
		UPDATE user_mfa SET totp_last_step = $2, failed_codes = 0, locked_until = NULL
		 WHERE user_id = $1 AND totp_last_step < $2
	`, userID, step)
	if err != nil {
		return fmt.Errorf("use totp step: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CodeFailed counts a wrong code and locks codes for a while after too many. The count is per account,
// so that fresh sign-in attempts do not reset it.
func (d *DB) CodeFailed(ctx context.Context, userID uuid.UUID) error {
	_, err := d.Pool.Exec(ctx, `
		INSERT INTO user_mfa (user_id, failed_codes) VALUES ($1, 1)
		ON CONFLICT (user_id) DO UPDATE SET
		  failed_codes = CASE WHEN user_mfa.failed_codes + 1 >= $2 THEN 0 ELSE user_mfa.failed_codes + 1 END,
		  locked_until = CASE WHEN user_mfa.failed_codes + 1 >= $2 THEN now() + $3::interval ELSE user_mfa.locked_until END
	`, userID, maxFailedCodes, codeLockout)
	if err != nil {
		return fmt.Errorf("count wrong code: %w", err)
	}
	return nil
}

// ConfirmTOTP turns the pending secret on. When it is the first second step, the recovery codes are
// stored in the same transaction, and stored reports whether they were.
func (d *DB) ConfirmTOTP(ctx context.Context, userID uuid.UUID, step int64, recovery [][]byte) (stored bool, err error) {
	err = d.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE user_mfa SET totp_confirmed_at = now(), totp_last_step = $2, failed_codes = 0
			 WHERE user_id = $1 AND totp_secret IS NOT NULL AND totp_confirmed_at IS NULL
		`, userID, step)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		stored, err = firstRecoveryCodes(ctx, tx, userID, recovery)
		return err
	})
	return stored, err
}

func firstRecoveryCodes(ctx context.Context, tx pgx.Tx, userID uuid.UUID, hashes [][]byte) (bool, error) {
	var have bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM mfa_recovery_codes WHERE user_id = $1)`, userID).Scan(&have); err != nil || have {
		return false, err
	}
	return true, putRecoveryCodes(ctx, tx, userID, hashes)
}

func putRecoveryCodes(ctx context.Context, tx pgx.Tx, userID uuid.UUID, hashes [][]byte) error {
	if _, err := tx.Exec(ctx, `DELETE FROM mfa_recovery_codes WHERE user_id = $1`, userID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO mfa_recovery_codes (user_id, code_hash) SELECT $1, unnest($2::bytea[])`, userID, hashes)
	return err
}

// ReplaceRecoveryCodes invalidates the old codes.
func (d *DB) ReplaceRecoveryCodes(ctx context.Context, userID uuid.UUID, hashes [][]byte) error {
	return d.tx(ctx, func(tx pgx.Tx) error { return putRecoveryCodes(ctx, tx, userID, hashes) })
}

// UseRecoveryCode consumes a code, or returns ErrNotFound.
func (d *DB) UseRecoveryCode(ctx context.Context, userID uuid.UUID, hash []byte) error {
	tag, err := d.Pool.Exec(ctx, `DELETE FROM mfa_recovery_codes WHERE user_id = $1 AND code_hash = $2`, userID, hash)
	if err != nil {
		return fmt.Errorf("use recovery code: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RemoveTOTP turns the authenticator app off.
func (d *DB) RemoveTOTP(ctx context.Context, userID uuid.UUID) error {
	return d.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE user_mfa SET totp_nonce = NULL, totp_secret = NULL, totp_confirmed_at = NULL WHERE user_id = $1`, userID); err != nil {
			return err
		}
		return dropUnusedCodes(ctx, tx, userID)
	})
}

// dropUnusedCodes removes the recovery codes together with the last second step.
func dropUnusedCodes(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		DELETE FROM mfa_recovery_codes WHERE user_id = $1
		   AND NOT EXISTS (SELECT 1 FROM passkeys WHERE user_id = $1)
		   AND NOT EXISTS (SELECT 1 FROM user_mfa WHERE user_id = $1 AND totp_confirmed_at IS NOT NULL)
	`, userID)
	return err
}

// AddPasskey stores a credential, with recovery codes when it is the first second step.
func (d *DB) AddPasskey(ctx context.Context, p Passkey, recovery [][]byte) (Passkey, bool, error) {
	p.ID = newUUIDv7()
	stored := false
	err := d.tx(ctx, func(tx pgx.Tx) error {
		// The row lock makes the count and the insert one step for this user.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, p.UserID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM passkeys WHERE user_id = $1`, p.UserID).Scan(&n); err != nil {
			return err
		}
		if n >= maxPasskeys {
			return ErrTooManyPasskeys
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO passkeys (id, user_id, credential_id, public_key, sign_count, name)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING created_at
		`, p.ID, p.UserID, p.CredentialID, p.PublicKey, int64(p.SignCount), p.Name).Scan(&p.CreatedAt)
		if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrPasskeyExists
		}
		if err != nil {
			return err
		}
		stored, err = firstRecoveryCodes(ctx, tx, p.UserID, recovery)
		return err
	})
	return p, stored, err
}

// RemovePasskey deletes one of the user's own passkeys.
func (d *DB) RemovePasskey(ctx context.Context, userID, id uuid.UUID) error {
	return d.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM passkeys WHERE id = $1 AND user_id = $2`, id, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return dropUnusedCodes(ctx, tx, userID)
	})
}

// FindPasskey looks a credential up by the id that the browser sent.
func (d *DB) FindPasskey(ctx context.Context, credentialID []byte) (Passkey, User, error) {
	var u User
	p, err := scanPasskey(d.Pool.QueryRow(ctx, `
		SELECT id, name, created_at, last_used_at, user_id, credential_id, public_key, sign_count
		  FROM passkeys WHERE credential_id = $1
	`, credentialID))
	if err == nil {
		err = d.Pool.QueryRow(ctx, `SELECT id, email, password_hash, is_admin, created_at FROM users WHERE id = $1`, p.UserID).
			Scan(&u.ID, &u.Email, &u.PasswordHash, &u.IsAdmin, &u.CreatedAt)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return p, u, ErrNotFound
	}
	if err != nil {
		return p, u, fmt.Errorf("find passkey: %w", err)
	}
	return p, u, nil
}

// PasskeyUsed stores the new signature counter.
func (d *DB) PasskeyUsed(ctx context.Context, id uuid.UUID, count uint32) error {
	_, err := d.Pool.Exec(ctx, `UPDATE passkeys SET sign_count = $2, last_used_at = now() WHERE id = $1`, id, int64(count))
	return err
}

// CreateChallenge stores a pending step.
func (d *DB) CreateChallenge(ctx context.Context, tokenHash []byte, userID *uuid.UUID, purpose string, challenge []byte, ttl time.Duration) error {
	_, err := d.Pool.Exec(ctx, `
		INSERT INTO auth_challenges (token_hash, user_id, purpose, challenge, expires_at)
		VALUES ($1, $2, $3, $4, now() + $5::interval)
	`, tokenHash, userID, purpose, challenge, ttl)
	if err != nil {
		return fmt.Errorf("create challenge: %w", err)
	}
	return nil
}

// TryChallenge counts one attempt on a pending step and returns it. It returns ErrNotFound for one that
// is unknown, expired or used up.
func (d *DB) TryChallenge(ctx context.Context, tokenHash []byte, purposes ...string) (Challenge, error) {
	var c Challenge
	err := d.Pool.QueryRow(ctx, `
		UPDATE auth_challenges SET attempts = attempts + 1
		 WHERE token_hash = $1 AND purpose = ANY($2) AND expires_at > now() AND attempts < $3
		 RETURNING user_id, challenge
	`, tokenHash, purposes, maxChallengeAttempts).Scan(&c.UserID, &c.Challenge)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, fmt.Errorf("load challenge: %w", err)
	}
	return c, nil
}

// FinishChallenge consumes a step after it succeeded. Only one of two parallel requests gets nil.
func (d *DB) FinishChallenge(ctx context.Context, tokenHash []byte) error {
	tag, err := d.Pool.Exec(ctx, `DELETE FROM auth_challenges WHERE token_hash = $1`, tokenHash)
	if err != nil {
		return fmt.Errorf("finish challenge: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ConfirmSession records that the password was just entered again.
func (d *DB) ConfirmSession(ctx context.Context, tokenHash []byte) error {
	_, err := d.Pool.Exec(ctx, `UPDATE sessions SET reauth_at = now() WHERE token_hash = $1`, tokenHash)
	return err
}

// SessionConfirmed reports whether the user signed in or entered the password again within the window.
func (d *DB) SessionConfirmed(ctx context.Context, tokenHash []byte, window time.Duration) (bool, error) {
	var ok bool
	err := d.Pool.QueryRow(ctx, `
		SELECT COALESCE(reauth_at, created_at) > now() - $2::interval FROM sessions WHERE token_hash = $1
	`, tokenHash, window).Scan(&ok)
	return ok, err
}

func (d *DB) tx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, d.Pool, fn)
}
