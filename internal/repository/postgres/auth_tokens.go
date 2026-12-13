package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
)

type AuthTokenRepository struct {
	db DBTX
}

func NewAuthTokenRepository(db DBTX) *AuthTokenRepository {
	return &AuthTokenRepository{db: db}
}

func (r *AuthTokenRepository) ReplaceEmailOTP(ctx context.Context, db DBTX, userID uuid.UUID, codeHash string, expiresAt time.Time) error {
	return r.replaceOTP(ctx, db, "email_verification_tokens", userID, codeHash, expiresAt)
}

func (r *AuthTokenRepository) ReplacePasswordResetOTP(ctx context.Context, db DBTX, userID uuid.UUID, codeHash string, expiresAt time.Time) error {
	return r.replaceOTP(ctx, db, "password_reset_tokens", userID, codeHash, expiresAt)
}

func (r *AuthTokenRepository) replaceOTP(ctx context.Context, db DBTX, table string, userID uuid.UUID, codeHash string, expiresAt time.Time) error {
	if db == nil {
		db = r.db
	}
	if _, err := db.Exec(ctx, "UPDATE "+table+" SET used_at = NOW() WHERE user_id = $1 AND used_at IS NULL", userID); err != nil {
		return err
	}
	_, err := db.Exec(ctx, "INSERT INTO "+table+" (user_id, code_hash, expires_at) VALUES ($1, $2, $3)", userID, codeHash, expiresAt)
	return err
}

func (r *AuthTokenRepository) GetLatestActiveEmailOTP(ctx context.Context, db DBTX, userID uuid.UUID) (domain.OTPToken, error) {
	return r.getLatestActiveOTP(ctx, db, "email_verification_tokens", userID)
}

func (r *AuthTokenRepository) GetLatestActivePasswordResetOTP(ctx context.Context, db DBTX, userID uuid.UUID) (domain.OTPToken, error) {
	return r.getLatestActiveOTP(ctx, db, "password_reset_tokens", userID)
}

func (r *AuthTokenRepository) getLatestActiveOTP(ctx context.Context, db DBTX, table string, userID uuid.UUID) (domain.OTPToken, error) {
	if db == nil {
		db = r.db
	}
	var tok domain.OTPToken
	err := db.QueryRow(ctx, `
		SELECT id, user_id, code_hash, expires_at, used_at, attempts, created_at
		FROM `+table+`
		WHERE user_id = $1 AND used_at IS NULL
		ORDER BY created_at DESC
		LIMIT 1
		FOR UPDATE
	`, userID).Scan(&tok.ID, &tok.UserID, &tok.CodeHash, &tok.ExpiresAt, &tok.UsedAt, &tok.Attempts, &tok.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.OTPToken{}, ErrNotFound
	}
	return tok, err
}

func (r *AuthTokenRepository) IncrementEmailOTPAttempts(ctx context.Context, db DBTX, tokenID uuid.UUID) error {
	return r.incrementAttempts(ctx, db, "email_verification_tokens", tokenID)
}

func (r *AuthTokenRepository) IncrementPasswordResetOTPAttempts(ctx context.Context, db DBTX, tokenID uuid.UUID) error {
	return r.incrementAttempts(ctx, db, "password_reset_tokens", tokenID)
}

func (r *AuthTokenRepository) incrementAttempts(ctx context.Context, db DBTX, table string, tokenID uuid.UUID) error {
	if db == nil {
		db = r.db
	}
	_, err := db.Exec(ctx, "UPDATE "+table+" SET attempts = attempts + 1 WHERE id = $1", tokenID)
	return err
}

func (r *AuthTokenRepository) MarkEmailOTPUsed(ctx context.Context, db DBTX, tokenID uuid.UUID) error {
	return r.markUsed(ctx, db, "email_verification_tokens", tokenID)
}

func (r *AuthTokenRepository) MarkPasswordResetOTPUsed(ctx context.Context, db DBTX, tokenID uuid.UUID) error {
	return r.markUsed(ctx, db, "password_reset_tokens", tokenID)
}

func (r *AuthTokenRepository) markUsed(ctx context.Context, db DBTX, table string, tokenID uuid.UUID) error {
	if db == nil {
		db = r.db
	}
	_, err := db.Exec(ctx, "UPDATE "+table+" SET used_at = NOW() WHERE id = $1", tokenID)
	return err
}

func (r *AuthTokenRepository) CreateRefreshToken(ctx context.Context, db DBTX, tok domain.RefreshToken) (domain.RefreshToken, error) {
	if db == nil {
		db = r.db
	}
	err := db.QueryRow(ctx, `
		INSERT INTO refresh_tokens (user_id, family_id, token_hash, remember_me, expires_at, user_agent, ip_address)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, created_at
	`, tok.UserID, tok.FamilyID, tok.TokenHash, tok.RememberMe, tok.ExpiresAt, tok.UserAgent, tok.IPAddress).
		Scan(&tok.ID, &tok.CreatedAt)
	return tok, err
}

func (r *AuthTokenRepository) GetRefreshTokenByHashForUpdate(ctx context.Context, db DBTX, tokenHash string) (domain.RefreshToken, error) {
	if db == nil {
		db = r.db
	}
	var tok domain.RefreshToken
	err := db.QueryRow(ctx, `
		SELECT id, user_id, family_id, token_hash, remember_me, expires_at, revoked_at, replaced_by_id, user_agent, ip_address, created_at
		FROM refresh_tokens
		WHERE token_hash = $1
		FOR UPDATE
	`, tokenHash).Scan(
		&tok.ID, &tok.UserID, &tok.FamilyID, &tok.TokenHash, &tok.RememberMe,
		&tok.ExpiresAt, &tok.RevokedAt, &tok.ReplacedByID, &tok.UserAgent, &tok.IPAddress, &tok.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.RefreshToken{}, ErrNotFound
	}
	return tok, err
}

func (r *AuthTokenRepository) RotateRefreshToken(ctx context.Context, db DBTX, oldID, newID uuid.UUID) error {
	if db == nil {
		db = r.db
	}
	_, err := db.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = NOW(), replaced_by_id = $2 WHERE id = $1
	`, oldID, newID)
	return err
}

func (r *AuthTokenRepository) RevokeRefreshTokenFamily(ctx context.Context, db DBTX, familyID uuid.UUID) error {
	if db == nil {
		db = r.db
	}
	_, err := db.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = COALESCE(revoked_at, NOW()) WHERE family_id = $1
	`, familyID)
	return err
}

func (r *AuthTokenRepository) RevokeAllUserRefreshTokens(ctx context.Context, db DBTX, userID uuid.UUID) error {
	if db == nil {
		db = r.db
	}
	_, err := db.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = COALESCE(revoked_at, NOW()) WHERE user_id = $1 AND revoked_at IS NULL
	`, userID)
	return err
}

func (r *AuthTokenRepository) RevokeRefreshTokenByHash(ctx context.Context, db DBTX, tokenHash string) error {
	if db == nil {
		db = r.db
	}
	_, err := db.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = COALESCE(revoked_at, NOW()) WHERE token_hash = $1
	`, tokenHash)
	return err
}
