package service

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/repository/postgres"
)

type AuditService struct {
	repo   *postgres.AuditRepository
	logger *slog.Logger
}

func NewAuditService(repo *postgres.AuditRepository, logger *slog.Logger) *AuditService {
	if logger == nil {
		logger = slog.Default()
	}
	return &AuditService{repo: repo, logger: logger}
}

func (s *AuditService) Record(
	ctx context.Context,
	db postgres.DBTX,
	actorID *uuid.UUID,
	actorRole, action, entityType, entityID string,
	metadata map[string]any,
	ipAddress, userAgent *string,
) {
	if actorRole == "" {
		actorRole = "SYSTEM"
	}
	err := s.repo.Insert(ctx, db, domain.AuditLog{
		ActorID:    actorID,
		ActorRole:  actorRole,
		Action:     action,
		EntityType: entityType,
		EntityID:   entityID,
		Metadata:   metadata,
		IPAddress:  ipAddress,
		UserAgent:  userAgent,
	})
	if err != nil {
		s.logger.Warn("audit_log_insert_failed", slog.String("action", action), slog.Any("error", err))
	}
}
