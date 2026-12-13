package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
)

type AuditRepository struct {
	db DBTX
}

func NewAuditRepository(db DBTX) *AuditRepository {
	return &AuditRepository{db: db}
}

func (r *AuditRepository) Insert(ctx context.Context, db DBTX, logEntry domain.AuditLog) error {
	if db == nil {
		db = r.db
	}
	_, err := db.Exec(ctx, `
		INSERT INTO audit_logs (actor_id, actor_role, action, entity_type, entity_id, metadata, ip_address, user_agent)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, logEntry.ActorID, logEntry.ActorRole, logEntry.Action, logEntry.EntityType, logEntry.EntityID,
		marshalJSONMap(logEntry.Metadata), logEntry.IPAddress, logEntry.UserAgent)
	return err
}

func (r *AuditRepository) List(ctx context.Context, search string, page, size int) ([]domain.AuditLog, int64, error) {
	where := []string{"1=1"}
	args := make([]any, 0, 4)
	argIdx := 1

	if trimmed := strings.TrimSpace(search); trimmed != "" {
		like := "%" + trimmed + "%"
		where = append(where, fmt.Sprintf("(action ILIKE $%d OR entity_type ILIKE $%d OR entity_id ILIKE $%d OR actor_role ILIKE $%d)", argIdx, argIdx, argIdx, argIdx))
		args = append(args, like)
		argIdx++
	}

	whereClause := strings.Join(where, " AND ")
	var total int64
	if err := r.db.QueryRow(ctx, "SELECT COUNT(*) FROM audit_logs WHERE "+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, size, page*size)
	query := fmt.Sprintf(`
		SELECT id, actor_id, actor_role, action, entity_type, entity_id, metadata, ip_address, user_agent, created_at
		FROM audit_logs
		WHERE %s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argIdx, argIdx+1)

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]domain.AuditLog, 0)
	for rows.Next() {
		var item domain.AuditLog
		var metaRaw []byte
		var actorID *uuid.UUID
		if err := rows.Scan(
			&item.ID, &actorID, &item.ActorRole, &item.Action,
			&item.EntityType, &item.EntityID, &metaRaw,
			&item.IPAddress, &item.UserAgent, &item.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		item.ActorID = actorID
		item.Metadata = unmarshalJSONMap(metaRaw)
		items = append(items, item)
	}
	return items, total, rows.Err()
}
