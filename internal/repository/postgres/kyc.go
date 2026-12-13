package postgres

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
)

type KYCRepository struct {
	db DBTX
}

func NewKYCRepository(db DBTX) *KYCRepository {
	return &KYCRepository{db: db}
}

const kycCols = `
	id, user_id, region_code, provider_name, id_type, id_masked, id_hash,
	provider_reference, status, liveness_passed, liveness_reference,
	failure_reason, verified_at, created_at, updated_at
`

func scanKYC(row pgx.Row) (domain.KYCVerification, error) {
	var k domain.KYCVerification
	err := row.Scan(
		&k.ID, &k.UserID, &k.RegionCode, &k.ProviderName, &k.IDType, &k.IDMasked, &k.IDHash,
		&k.ProviderReference, &k.Status, &k.LivenessPassed, &k.LivenessReference,
		&k.FailureReason, &k.VerifiedAt, &k.CreatedAt, &k.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.KYCVerification{}, ErrNotFound
	}
	return k, err
}

func (r *KYCRepository) Create(ctx context.Context, db DBTX, k domain.KYCVerification) (domain.KYCVerification, error) {
	if db == nil {
		db = r.db
	}
	return scanKYC(db.QueryRow(ctx, `
		INSERT INTO kyc_verifications (
			user_id, region_code, provider_name, id_type, id_masked, id_hash,
			provider_reference, status, liveness_passed, liveness_reference, failure_reason, verified_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING `+kycCols,
		k.UserID, k.RegionCode, k.ProviderName, k.IDType, k.IDMasked, k.IDHash,
		k.ProviderReference, k.Status, k.LivenessPassed, k.LivenessReference, k.FailureReason, k.VerifiedAt,
	))
}

func (r *KYCRepository) GetLatestByUserID(ctx context.Context, db DBTX, userID uuid.UUID) (domain.KYCVerification, error) {
	if db == nil {
		db = r.db
	}
	return scanKYC(db.QueryRow(ctx, `
		SELECT `+kycCols+`
		FROM kyc_verifications
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT 1
	`, userID))
}

func (r *KYCRepository) GetByProviderReference(ctx context.Context, db DBTX, ref string) (domain.KYCVerification, error) {
	if db == nil {
		db = r.db
	}
	return scanKYC(db.QueryRow(ctx, `
		SELECT `+kycCols+`
		FROM kyc_verifications
		WHERE provider_reference = $1
		ORDER BY created_at DESC
		LIMIT 1
	`, ref))
}

func (r *KYCRepository) UpdateLiveness(ctx context.Context, db DBTX, id uuid.UUID, passed bool, livenessRef string, status domain.KYCStatus, failureReason *string) (domain.KYCVerification, error) {
	if db == nil {
		db = r.db
	}
	return scanKYC(db.QueryRow(ctx, `
		UPDATE kyc_verifications
		SET liveness_passed = $2,
		    liveness_reference = $3,
		    status = $4::varchar,
		    failure_reason = $5,
		    verified_at = CASE WHEN $4::varchar = 'APPROVED' THEN COALESCE(verified_at, NOW()) ELSE verified_at END,
		    updated_at = NOW()
		WHERE id = $1
		RETURNING `+kycCols, id, passed, livenessRef, status, failureReason))
}

func (r *KYCRepository) UpdateStatus(ctx context.Context, db DBTX, id uuid.UUID, status domain.KYCStatus, failureReason *string) (domain.KYCVerification, error) {
	if db == nil {
		db = r.db
	}
	return scanKYC(db.QueryRow(ctx, `
		UPDATE kyc_verifications
		SET status = $2::varchar,
		    failure_reason = $3,
		    liveness_passed = CASE WHEN $2::varchar = 'APPROVED' THEN TRUE ELSE liveness_passed END,
		    verified_at = CASE WHEN $2::varchar = 'APPROVED' THEN COALESCE(verified_at, NOW()) ELSE verified_at END,
		    updated_at = NOW()
		WHERE id = $1
		RETURNING `+kycCols, id, status, failureReason))
}
