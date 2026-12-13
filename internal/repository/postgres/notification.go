package postgres

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
)

type NotificationRepository struct {
	db DBTX
}

func NewNotificationRepository(db DBTX) *NotificationRepository {
	return &NotificationRepository{db: db}
}

func (r *NotificationRepository) Create(ctx context.Context, db DBTX, n domain.Notification) (domain.Notification, error) {
	if db == nil {
		db = r.db
	}
	var metaRaw []byte
	err := db.QueryRow(ctx, `
		INSERT INTO notifications (user_id, type, title, message, action_url, metadata)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, metadata, read_at, created_at
	`, n.UserID, n.Type, n.Title, n.Message, n.ActionURL, marshalJSONMap(n.Metadata)).
		Scan(&n.ID, &metaRaw, &n.ReadAt, &n.CreatedAt)
	n.Metadata = unmarshalJSONMap(metaRaw)
	return n, err
}

func (r *NotificationRepository) ListRecentByUser(ctx context.Context, userID uuid.UUID, limit int) ([]domain.Notification, int64, error) {
	var unread int64
	if err := r.db.QueryRow(ctx, `
		SELECT COUNT(*) FROM notifications WHERE user_id = $1 AND read_at IS NULL
	`, userID).Scan(&unread); err != nil {
		return nil, 0, err
	}

	rows, err := r.db.Query(ctx, `
		SELECT id, user_id, type, title, message, action_url, metadata, read_at, created_at
		FROM notifications
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]domain.Notification, 0)
	for rows.Next() {
		var n domain.Notification
		var metaRaw []byte
		if err := rows.Scan(&n.ID, &n.UserID, &n.Type, &n.Title, &n.Message, &n.ActionURL, &metaRaw, &n.ReadAt, &n.CreatedAt); err != nil {
			return nil, 0, err
		}
		n.Metadata = unmarshalJSONMap(metaRaw)
		out = append(out, n)
	}
	return out, unread, rows.Err()
}

func (r *NotificationRepository) MarkRead(ctx context.Context, userID, notificationID uuid.UUID) (domain.Notification, error) {
	var n domain.Notification
	var metaRaw []byte
	err := r.db.QueryRow(ctx, `
		UPDATE notifications
		SET read_at = COALESCE(read_at, NOW())
		WHERE id = $1 AND user_id = $2
		RETURNING id, user_id, type, title, message, action_url, metadata, read_at, created_at
	`, notificationID, userID).Scan(&n.ID, &n.UserID, &n.Type, &n.Title, &n.Message, &n.ActionURL, &metaRaw, &n.ReadAt, &n.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Notification{}, ErrNotFound
	}
	n.Metadata = unmarshalJSONMap(metaRaw)
	return n, err
}

func (r *NotificationRepository) MarkAllRead(ctx context.Context, userID uuid.UUID) (int64, error) {
	tag, err := r.db.Exec(ctx, `
		UPDATE notifications SET read_at = NOW() WHERE user_id = $1 AND read_at IS NULL
	`, userID)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (r *NotificationRepository) GetPreferences(ctx context.Context, userID uuid.UUID) (domain.NotificationPreference, error) {
	var p domain.NotificationPreference
	err := r.db.QueryRow(ctx, `
		INSERT INTO notification_preferences (user_id)
		VALUES ($1)
		ON CONFLICT (user_id) DO UPDATE SET user_id = EXCLUDED.user_id
		RETURNING user_id, email_salary_received, email_split_completed, email_transfer_failed,
		          email_payday_reminder, email_monthly_summary, in_app_enabled, updated_at
	`, userID).Scan(
		&p.UserID, &p.EmailSalaryReceived, &p.EmailSplitCompleted, &p.EmailTransferFailed,
		&p.EmailPaydayReminder, &p.EmailMonthlySummary, &p.InAppEnabled, &p.UpdatedAt,
	)
	return p, err
}

func (r *NotificationRepository) UpsertPreferences(ctx context.Context, p domain.NotificationPreference) (domain.NotificationPreference, error) {
	err := r.db.QueryRow(ctx, `
		INSERT INTO notification_preferences (
			user_id, email_salary_received, email_split_completed, email_transfer_failed,
			email_payday_reminder, email_monthly_summary, in_app_enabled, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
		ON CONFLICT (user_id) DO UPDATE SET
			email_salary_received = EXCLUDED.email_salary_received,
			email_split_completed = EXCLUDED.email_split_completed,
			email_transfer_failed = EXCLUDED.email_transfer_failed,
			email_payday_reminder = EXCLUDED.email_payday_reminder,
			email_monthly_summary = EXCLUDED.email_monthly_summary,
			in_app_enabled = EXCLUDED.in_app_enabled,
			updated_at = NOW()
		RETURNING user_id, email_salary_received, email_split_completed, email_transfer_failed,
		          email_payday_reminder, email_monthly_summary, in_app_enabled, updated_at
	`, p.UserID, p.EmailSalaryReceived, p.EmailSplitCompleted, p.EmailTransferFailed,
		p.EmailPaydayReminder, p.EmailMonthlySummary, p.InAppEnabled).Scan(
		&p.UserID, &p.EmailSalaryReceived, &p.EmailSplitCompleted, &p.EmailTransferFailed,
		&p.EmailPaydayReminder, &p.EmailMonthlySummary, &p.InAppEnabled, &p.UpdatedAt,
	)
	return p, err
}
