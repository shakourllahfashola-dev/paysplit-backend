package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
)

var ErrEmailAlreadyExists = errors.New("email already exists")

type UserRepository struct {
	db DBTX
}

func NewUserRepository(db DBTX) *UserRepository {
	return &UserRepository{db: db}
}

const userSelectColumns = `
	id, email, password_hash, first_name, last_name, phone_number, country_code,
	role, email_verified, email_verified_at, kyc_status, active, currency_code, timezone, created_at, updated_at
`

func scanUser(row pgx.Row) (domain.User, error) {
	var u domain.User
	err := row.Scan(
		&u.ID, &u.Email, &u.PasswordHash, &u.FirstName, &u.LastName,
		&u.PhoneNumber, &u.CountryCode, &u.Role, &u.EmailVerified,
		&u.EmailVerifiedAt, &u.KYCStatus, &u.Active, &u.CurrencyCode,
		&u.Timezone, &u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, ErrNotFound
	}
	return u, err
}

func (r *UserRepository) Create(ctx context.Context, db DBTX, u domain.User) (domain.User, error) {
	if db == nil {
		db = r.db
	}
	row := db.QueryRow(ctx, `
		INSERT INTO users (
			email, password_hash, first_name, last_name, phone_number, country_code,
			role, email_verified, email_verified_at, kyc_status, active, currency_code, timezone
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		RETURNING `+userSelectColumns,
		strings.ToLower(strings.TrimSpace(u.Email)), u.PasswordHash, u.FirstName, u.LastName,
		u.PhoneNumber, u.CountryCode, u.Role, u.EmailVerified, u.EmailVerifiedAt,
		u.KYCStatus, u.Active, u.CurrencyCode, u.Timezone,
	)
	created, err := scanUser(row)
	if err != nil && isUniqueViolation(err) {
		return domain.User{}, ErrEmailAlreadyExists
	}
	return created, err
}

func (r *UserRepository) GetByID(ctx context.Context, db DBTX, id uuid.UUID) (domain.User, error) {
	if db == nil {
		db = r.db
	}
	return scanUser(db.QueryRow(ctx, "SELECT "+userSelectColumns+" FROM users WHERE id = $1", id))
}

func (r *UserRepository) GetByEmail(ctx context.Context, db DBTX, email string) (domain.User, error) {
	if db == nil {
		db = r.db
	}
	return scanUser(db.QueryRow(ctx, "SELECT "+userSelectColumns+" FROM users WHERE LOWER(email) = LOWER($1)", strings.TrimSpace(email)))
}

func (r *UserRepository) MarkEmailVerified(ctx context.Context, db DBTX, userID uuid.UUID) (domain.User, error) {
	if db == nil {
		db = r.db
	}
	return scanUser(db.QueryRow(ctx, `
		UPDATE users
		SET email_verified = TRUE, email_verified_at = COALESCE(email_verified_at, NOW()), updated_at = NOW()
		WHERE id = $1
		RETURNING `+userSelectColumns, userID))
}

func (r *UserRepository) UpdatePasswordHash(ctx context.Context, db DBTX, userID uuid.UUID, hash string) error {
	if db == nil {
		db = r.db
	}
	tag, err := db.Exec(ctx, `UPDATE users SET password_hash = $2, updated_at = NOW() WHERE id = $1`, userID, hash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *UserRepository) UpdateOnboardingProfile(ctx context.Context, db DBTX, userID uuid.UUID, countryCode, phoneNumber, currencyCode, timezone string) (domain.User, error) {
	if db == nil {
		db = r.db
	}
	return scanUser(db.QueryRow(ctx, `
		UPDATE users
		SET country_code = $2, phone_number = $3, currency_code = $4, timezone = $5, updated_at = NOW()
		WHERE id = $1
		RETURNING `+userSelectColumns, userID, countryCode, phoneNumber, currencyCode, timezone))
}

func (r *UserRepository) UpdateProfile(ctx context.Context, db DBTX, userID uuid.UUID, firstName, lastName string, phoneNumber *string, timezone string) (domain.User, error) {
	if db == nil {
		db = r.db
	}
	return scanUser(db.QueryRow(ctx, `
		UPDATE users
		SET first_name = $2, last_name = $3, phone_number = $4, timezone = $5, updated_at = NOW()
		WHERE id = $1
		RETURNING `+userSelectColumns, userID, firstName, lastName, phoneNumber, timezone))
}

func (r *UserRepository) UpdateKYCStatus(ctx context.Context, db DBTX, userID uuid.UUID, status domain.KYCStatus) (domain.User, error) {
	if db == nil {
		db = r.db
	}
	return scanUser(db.QueryRow(ctx, `
		UPDATE users SET kyc_status = $2, updated_at = NOW() WHERE id = $1
		RETURNING `+userSelectColumns, userID, status))
}

func (r *UserRepository) UpdateActiveStatus(ctx context.Context, db DBTX, userID uuid.UUID, active bool) (domain.User, error) {
	if db == nil {
		db = r.db
	}
	return scanUser(db.QueryRow(ctx, `
		UPDATE users SET active = $2, updated_at = NOW() WHERE id = $1
		RETURNING `+userSelectColumns, userID, active))
}

func (r *UserRepository) ListCustomers(ctx context.Context, search, kycStatus, accountStatus string, page, size int) ([]domain.User, int64, error) {
	where := []string{"role = 'CUSTOMER'"}
	args := make([]any, 0, 6)
	argIdx := 1

	if trimmed := strings.TrimSpace(search); trimmed != "" {
		like := "%" + trimmed + "%"
		where = append(where, fmt.Sprintf("(first_name ILIKE $%d OR last_name ILIKE $%d OR email ILIKE $%d OR COALESCE(phone_number,'') ILIKE $%d)", argIdx, argIdx, argIdx, argIdx))
		args = append(args, like)
		argIdx++
	}
	if s := strings.ToUpper(strings.TrimSpace(kycStatus)); s != "" && s != "ALL" {
		where = append(where, fmt.Sprintf("kyc_status = $%d", argIdx))
		args = append(args, s)
		argIdx++
	}
	switch strings.ToUpper(strings.TrimSpace(accountStatus)) {
	case "ACTIVE":
		where = append(where, "active = TRUE")
	case "SUSPENDED":
		where = append(where, "active = FALSE")
	}

	whereClause := strings.Join(where, " AND ")
	var total int64
	if err := r.db.QueryRow(ctx, "SELECT COUNT(*) FROM users WHERE "+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, size, page*size)
	query := fmt.Sprintf(`
		SELECT %s
		FROM users
		WHERE %s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, userSelectColumns, whereClause, argIdx, argIdx+1)

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	users := make([]domain.User, 0)
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, 0, err
		}
		users = append(users, u)
	}
	return users, total, rows.Err()
}

type UserCounts struct {
	TotalUsers               int64
	VerifiedUsers            int64
	PendingVerificationUsers int64
	SuspendedUsers           int64
}

func (r *UserRepository) CountCustomerStats(ctx context.Context) (UserCounts, error) {
	var counts UserCounts
	err := r.db.QueryRow(ctx, `
		SELECT
			COUNT(*) AS total_users,
			COUNT(*) FILTER (WHERE kyc_status = 'APPROVED') AS verified_users,
			COUNT(*) FILTER (WHERE kyc_status IN ('NOT_STARTED', 'IN_PROGRESS', 'PENDING_REVIEW', 'ACTION_REQUIRED', 'RE_VERIFICATION_REQUIRED')) AS pending_users,
			COUNT(*) FILTER (WHERE active = FALSE) AS suspended_users
		FROM users
		WHERE role = 'CUSTOMER'
	`).Scan(&counts.TotalUsers, &counts.VerifiedUsers, &counts.PendingVerificationUsers, &counts.SuspendedUsers)
	return counts, err
}
