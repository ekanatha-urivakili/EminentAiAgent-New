package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Notification is a persisted Dot/activity item for a user.
type Notification struct {
	ID           uuid.UUID  `json:"id"`
	UserID       uuid.UUID  `json:"user_id"`
	Title        string     `json:"title"`
	Body         string     `json:"body"`
	Kind         string     `json:"kind"`
	ResourceType string     `json:"resource_type,omitempty"`
	ResourceID   string     `json:"resource_id,omitempty"`
	ReadAt       *time.Time `json:"read_at"`
	CreatedAt    time.Time  `json:"created_at"`
}

// ListNotifications returns the user's notifications, newest first, along with the unread count.
func (d *DB) ListNotifications(ctx context.Context, userID uuid.UUID, limit int) ([]Notification, int, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := d.Pool.Query(ctx, `
		SELECT id, user_id, title, body, kind, resource_type, resource_id, read_at, created_at
		  FROM notifications
		 WHERE user_id = $1
		 ORDER BY created_at DESC, id DESC
		 LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, 0, wrapErr("list notifications", err)
	}
	defer rows.Close()

	out := make([]Notification, 0)
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.UserID, &n.Title, &n.Body, &n.Kind, &n.ResourceType, &n.ResourceID, &n.ReadAt, &n.CreatedAt); err != nil {
			return nil, 0, fmt.Errorf("scan notification: %w", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var unread int
	if err := d.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM notifications WHERE user_id = $1 AND read_at IS NULL`, userID).Scan(&unread); err != nil {
		return nil, 0, fmt.Errorf("count unread notifications: %w", err)
	}
	return out, unread, nil
}

// CreateNotification inserts a new notification for userID.
func (d *DB) CreateNotification(ctx context.Context, userID uuid.UUID, title, body, kind, resourceType, resourceID string) (Notification, error) {
	if kind == "" {
		kind = "info"
	}
	id := newUUIDv7()
	var n Notification
	err := d.Pool.QueryRow(ctx, `
		INSERT INTO notifications (id, user_id, title, body, kind, resource_type, resource_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, user_id, title, body, kind, resource_type, resource_id, read_at, created_at
	`, id, userID, title, body, kind, resourceType, resourceID).Scan(
		&n.ID, &n.UserID, &n.Title, &n.Body, &n.Kind, &n.ResourceType, &n.ResourceID, &n.ReadAt, &n.CreatedAt,
	)
	if err != nil {
		return Notification{}, wrapErr("create notification", err)
	}
	return n, nil
}

// MarkNotificationRead marks one owner-scoped notification as read or unread.
func (d *DB) MarkNotificationRead(ctx context.Context, userID, id uuid.UUID, read bool) (Notification, error) {
	var n Notification
	err := d.Pool.QueryRow(ctx, `
		UPDATE notifications
		   SET read_at = CASE WHEN $3 THEN COALESCE(read_at, now()) ELSE NULL END
		 WHERE id = $1 AND user_id = $2
		RETURNING id, user_id, title, body, kind, resource_type, resource_id, read_at, created_at
	`, id, userID, read).Scan(
		&n.ID, &n.UserID, &n.Title, &n.Body, &n.Kind, &n.ResourceType, &n.ResourceID, &n.ReadAt, &n.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Notification{}, ErrNotFound
	}
	if err != nil {
		return Notification{}, fmt.Errorf("mark notification read: %w", err)
	}
	return n, nil
}

// MarkAllNotificationsRead marks all unread notifications for userID as read.
func (d *DB) MarkAllNotificationsRead(ctx context.Context, userID uuid.UUID) error {
	if _, err := d.Pool.Exec(ctx, `
		UPDATE notifications SET read_at = now() WHERE user_id = $1 AND read_at IS NULL
	`, userID); err != nil {
		return fmt.Errorf("mark all notifications read: %w", err)
	}
	return nil
}

// DeleteNotification deletes one owner-scoped notification.
func (d *DB) DeleteNotification(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := d.Pool.Exec(ctx, `DELETE FROM notifications WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return fmt.Errorf("delete notification: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
