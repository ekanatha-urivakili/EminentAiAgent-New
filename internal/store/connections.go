package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eminentai/eminentai-local/internal/connectors"
)

// grantSecret is the only secret a connector has: the encrypted OAuth grant.
const grantSecret = "oauth"

// Connection is a connector that the user has signed in to. The grant is encrypted.
type Connection struct {
	ID                uuid.UUID
	Enabled           bool
	PolicyProfile     string
	Nonce, Ciphertext []byte
}

// SaveConnection stores the encrypted grant for a connector of the catalog and switches it on. It adds
// the connector again if the user had removed it.
func (d *DB) SaveConnection(ctx context.Context, userID uuid.UUID, c connectors.SuggestedConnector, nonce, ciphertext []byte) error {
	return d.tx(ctx, func(tx pgx.Tx) error {
		cfg, err := json.Marshal(map[string]any{"slug": c.ID, "description": c.Description, "roles": c.Roles, "builtin": true})
		if err != nil {
			return err
		}
		// A connector of that name exists for every account, unless it was removed.
		var id uuid.UUID
		err = tx.QueryRow(ctx, `
			INSERT INTO connectors (id, user_id, name, transport, config_json, enabled, policy_profile)
			VALUES ($1, $2, $3, $4, $5::jsonb, true, $6)
			ON CONFLICT (user_id, name) DO UPDATE SET enabled = true, config_json = EXCLUDED.config_json, transport = EXCLUDED.transport
			RETURNING id
		`, newUUIDv7(), userID, c.Name, c.Transport, string(cfg), string(c.DefaultProfile)).Scan(&id)
		if err != nil {
			return fmt.Errorf("save connector: %w", err)
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO connector_secrets (connector_id, name, nonce, ciphertext) VALUES ($1, $2, $3, $4)
			ON CONFLICT (connector_id, name) DO UPDATE SET nonce = EXCLUDED.nonce, ciphertext = EXCLUDED.ciphertext
		`, id, grantSecret, nonce, ciphertext)
		if err != nil {
			return fmt.Errorf("save connection: %w", err)
		}
		return nil
	})
}

// GetConnection returns the user's connection to the service with that connector name, or ErrNotFound.
func (d *DB) GetConnection(ctx context.Context, userID uuid.UUID, name string) (Connection, error) {
	var c Connection
	err := d.Pool.QueryRow(ctx, `
		SELECT c.id, c.enabled, c.policy_profile, s.nonce, s.ciphertext
		  FROM connectors c JOIN connector_secrets s ON s.connector_id = c.id AND s.name = $3
		 WHERE c.user_id = $1 AND c.name = $2
	`, userID, name, grantSecret).Scan(&c.ID, &c.Enabled, &c.PolicyProfile, &c.Nonce, &c.Ciphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return Connection{}, ErrNotFound
	}
	if err != nil {
		return Connection{}, fmt.Errorf("get connection: %w", err)
	}
	return c, nil
}

// UpdateGrant replaces the grant after a token refresh. It does not bring back a connection that the
// user ended in the meantime.
func (d *DB) UpdateGrant(ctx context.Context, userID, connectorID uuid.UUID, nonce, ciphertext []byte) error {
	tag, err := d.Pool.Exec(ctx, `
		UPDATE connector_secrets s SET nonce = $4, ciphertext = $5
		  FROM connectors c
		 WHERE s.connector_id = c.id AND c.id = $2 AND c.user_id = $1 AND s.name = $3
	`, userID, connectorID, grantSecret, nonce, ciphertext)
	if err != nil {
		return fmt.Errorf("update grant: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteConnection forgets the grant. The connector stays in the list.
func (d *DB) DeleteConnection(ctx context.Context, userID uuid.UUID, name string) error {
	_, err := d.Pool.Exec(ctx, `
		DELETE FROM connector_secrets s USING connectors c
		 WHERE s.connector_id = c.id AND c.user_id = $1 AND c.name = $2
	`, userID, name)
	if err != nil {
		return fmt.Errorf("delete connection: %w", err)
	}
	return nil
}
