package store

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/google/uuid"
)

// AuditEvent captures an append-only compliance/security event (zero raw secrets or PII).
type AuditEvent struct {
	UserID         *uuid.UUID
	ActorType      string // user | agent | system
	Action         string
	ResourceType   string
	ResourceID     string
	ModelDigest    string
	PromptVersion  string
	PolicyDecision string
	Tainted        bool
	OutcomeSummary string // hashed before storage so raw sensitive output never lands in audit_events
}

// RecordAuditEvent appends an immutable compliance event to PostgreSQL audit_events.
func (d *DB) RecordAuditEvent(ctx context.Context, ev AuditEvent) error {
	var outcomeHash []byte
	if ev.OutcomeSummary != "" {
		sum := sha256.Sum256([]byte(ev.OutcomeSummary))
		outcomeHash = sum[:]
	}
	_, err := d.Pool.Exec(ctx, `
		INSERT INTO audit_events (
			id, user_id, actor_type, action, resource_type, resource_id,
			model_digest, prompt_version, policy_decision, tainted, outcome_hash
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`,
		newUUIDv7(), ev.UserID, ev.ActorType, ev.Action, ev.ResourceType, ev.ResourceID,
		ev.ModelDigest, ev.PromptVersion, ev.PolicyDecision, ev.Tainted, outcomeHash,
	)
	if err != nil {
		return fmt.Errorf("record audit event: %w", err)
	}
	return nil
}
