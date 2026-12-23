package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/eminentai/eminentai-local/internal/connectors"
)

var ErrDuplicate = errors.New("a record with that name already exists")

// Plugin represents a user-owned connector/plugin row in PostgreSQL.
type Plugin struct {
	ID            uuid.UUID       `json:"id"`
	UserID        uuid.UUID       `json:"user_id"`
	Name          string          `json:"name"`
	Transport     string          `json:"transport"`
	Config        json.RawMessage `json:"config"`
	Enabled       bool            `json:"enabled"`
	PolicyProfile string          `json:"policy_profile"`
	Connected     bool            `json:"connected"` // the user has signed in to the service
}

const pluginColumns = `id, user_id, name, transport, config_json, enabled, policy_profile,
	EXISTS (SELECT 1 FROM connector_secrets s WHERE s.connector_id = connectors.id)`

// ListPlugins returns all plugins for userID, seeding default catalog entries on first access so
// every plugin's state is persisted in PostgreSQL rather than hardcoded in the browser.
func (d *DB) ListPlugins(ctx context.Context, userID uuid.UUID) ([]Plugin, error) {
	items, err := d.queryPlugins(ctx, userID)
	if err != nil {
		return nil, err
	}
	if len(items) > 0 {
		return items, nil
	}
	if err := d.seedDefaultPlugins(ctx, userID); err != nil {
		return nil, err
	}
	return d.queryPlugins(ctx, userID)
}

func (d *DB) queryPlugins(ctx context.Context, userID uuid.UUID) ([]Plugin, error) {
	rows, err := d.Pool.Query(ctx, `
		SELECT `+pluginColumns+`
		  FROM connectors
		 WHERE user_id = $1
		 ORDER BY enabled DESC, lower(name) ASC
	`, userID)
	if err != nil {
		return nil, wrapErr("list plugins", err)
	}
	defer rows.Close()

	out := make([]Plugin, 0)
	for rows.Next() {
		var p Plugin
		var raw []byte
		if err := rows.Scan(&p.ID, &p.UserID, &p.Name, &p.Transport, &raw, &p.Enabled, &p.PolicyProfile, &p.Connected); err != nil {
			return nil, fmt.Errorf("scan plugin: %w", err)
		}
		p.Config = append(json.RawMessage(nil), raw...)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (d *DB) seedDefaultPlugins(ctx context.Context, userID uuid.UUID) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin seed plugins: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, c := range connectors.SuggestedCatalog() {
		cfg, _ := json.Marshal(map[string]any{
			"slug":        c.ID,
			"description": c.Description,
			"roles":       c.Roles,
			"builtin":     true,
		})
		enabled := c.ID == "filesystem" || c.ID == "fetch"
		if _, err := tx.Exec(ctx, `
			INSERT INTO connectors (id, user_id, name, transport, config_json, enabled, policy_profile)
			VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7)
			ON CONFLICT (user_id, name) DO NOTHING
		`, newUUIDv7(), userID, c.Name, c.Transport, string(cfg), enabled, string(c.DefaultProfile)); err != nil {
			return wrapErr("seed plugin "+c.Name, err)
		}
	}
	return tx.Commit(ctx)
}

// CreatePlugin inserts a new user-defined plugin row.
func (d *DB) CreatePlugin(ctx context.Context, userID uuid.UUID, name, transport string, config json.RawMessage, enabled bool, policyProfile string) (Plugin, error) {
	if len(config) == 0 {
		config = json.RawMessage(`{}`)
	}
	id := newUUIDv7()
	var p Plugin
	var raw []byte
	err := d.Pool.QueryRow(ctx, `
		INSERT INTO connectors (id, user_id, name, transport, config_json, enabled, policy_profile)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7)
		RETURNING `+pluginColumns+`
	`, id, userID, name, transport, string(config), enabled, policyProfile).Scan(
		&p.ID, &p.UserID, &p.Name, &p.Transport, &raw, &p.Enabled, &p.PolicyProfile, &p.Connected,
	)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return Plugin{}, ErrDuplicate
	}
	if err != nil {
		return Plugin{}, wrapErr("create plugin", err)
	}
	p.Config = append(json.RawMessage(nil), raw...)
	return p, nil
}

// PluginPatch holds optional fields to update on a plugin.
type PluginPatch struct {
	Name          *string
	Enabled       *bool
	PolicyProfile *string
	Config        *json.RawMessage
}

// UpdatePlugin updates an owner-scoped plugin.
func (d *DB) UpdatePlugin(ctx context.Context, userID, pluginID uuid.UUID, patch PluginPatch) (Plugin, error) {
	var cfgStr *string
	if patch.Config != nil {
		s := string(*patch.Config)
		cfgStr = &s
	}
	var p Plugin
	var raw []byte
	err := d.Pool.QueryRow(ctx, `
		UPDATE connectors SET
		       name           = COALESCE($3, name),
		       enabled        = COALESCE($4, enabled),
		       policy_profile = COALESCE($5, policy_profile),
		       config_json    = COALESCE($6::jsonb, config_json)
		 WHERE id = $1 AND user_id = $2
		RETURNING `+pluginColumns+`
	`, pluginID, userID, patch.Name, patch.Enabled, patch.PolicyProfile, cfgStr).Scan(
		&p.ID, &p.UserID, &p.Name, &p.Transport, &raw, &p.Enabled, &p.PolicyProfile, &p.Connected,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Plugin{}, ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return Plugin{}, ErrDuplicate
	}
	if err != nil {
		return Plugin{}, wrapErr("update plugin", err)
	}
	p.Config = append(json.RawMessage(nil), raw...)
	return p, nil
}

// DeletePlugin deletes an owner-scoped plugin.
func (d *DB) DeletePlugin(ctx context.Context, userID, pluginID uuid.UUID) error {
	tag, err := d.Pool.Exec(ctx, `DELETE FROM connectors WHERE id = $1 AND user_id = $2`, pluginID, userID)
	if err != nil {
		return fmt.Errorf("delete plugin: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
