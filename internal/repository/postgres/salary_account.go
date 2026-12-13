package postgres

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
)

type SalaryAccountRepository struct {
	db DBTX
}

func NewSalaryAccountRepository(db DBTX) *SalaryAccountRepository {
	return &SalaryAccountRepository{db: db}
}

const salaryAcctCols = `
	id, user_id, provider_name, provider_customer_code, provider_account_id,
	bank_name, account_number, account_name, currency_code, status,
	employer_name, expected_salary_minor, expected_salary_day,
	provisioned_at, created_at, updated_at
`

func scanSalaryAccount(row pgx.Row) (domain.SalaryAccount, error) {
	var s domain.SalaryAccount
	err := row.Scan(
		&s.ID, &s.UserID, &s.ProviderName, &s.ProviderCustomerCode, &s.ProviderAccountID,
		&s.BankName, &s.AccountNumber, &s.AccountName, &s.CurrencyCode, &s.Status,
		&s.EmployerName, &s.ExpectedSalaryMinor, &s.ExpectedSalaryDay,
		&s.ProvisionedAt, &s.CreatedAt, &s.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SalaryAccount{}, ErrNotFound
	}
	return s, err
}

func (r *SalaryAccountRepository) GetByUserID(ctx context.Context, db DBTX, userID uuid.UUID) (domain.SalaryAccount, error) {
	if db == nil {
		db = r.db
	}
	return scanSalaryAccount(db.QueryRow(ctx, "SELECT "+salaryAcctCols+" FROM salary_accounts WHERE user_id = $1", userID))
}

func (r *SalaryAccountRepository) GetByAccountNumber(ctx context.Context, db DBTX, accountNumber string) (domain.SalaryAccount, error) {
	if db == nil {
		db = r.db
	}
	return scanSalaryAccount(db.QueryRow(ctx, "SELECT "+salaryAcctCols+" FROM salary_accounts WHERE account_number = $1", accountNumber))
}

func (r *SalaryAccountRepository) GetByCustomerCode(ctx context.Context, db DBTX, customerCode string) (domain.SalaryAccount, error) {
	if db == nil {
		db = r.db
	}
	return scanSalaryAccount(db.QueryRow(ctx, "SELECT "+salaryAcctCols+" FROM salary_accounts WHERE provider_customer_code = $1", customerCode))
}

func (r *SalaryAccountRepository) Create(ctx context.Context, db DBTX, s domain.SalaryAccount) (domain.SalaryAccount, error) {
	if db == nil {
		db = r.db
	}
	return scanSalaryAccount(db.QueryRow(ctx, `
		INSERT INTO salary_accounts (
			user_id, provider_name, provider_customer_code, provider_account_id,
			bank_name, account_number, account_name, currency_code, status, provisioned_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, COALESCE($10, NOW()))
		RETURNING `+salaryAcctCols,
		s.UserID, s.ProviderName, s.ProviderCustomerCode, s.ProviderAccountID,
		s.BankName, s.AccountNumber, s.AccountName, s.CurrencyCode, s.Status, s.ProvisionedAt,
	))
}

func (r *SalaryAccountRepository) UpdateSchedule(ctx context.Context, db DBTX, userID uuid.UUID, employer string, expectedMinor money.MinorUnits, expectedDay int16) (domain.SalaryAccount, error) {
	if db == nil {
		db = r.db
	}
	return scanSalaryAccount(db.QueryRow(ctx, `
		UPDATE salary_accounts
		SET employer_name = $2, expected_salary_minor = $3, expected_salary_day = $4, updated_at = NOW()
		WHERE user_id = $1
		RETURNING `+salaryAcctCols, userID, employer, expectedMinor, expectedDay))
}

type ActiveSalaryReminderTarget struct {
	UserID              uuid.UUID
	Email               string
	FirstName           string
	Timezone            string
	CurrencyCode        string
	BankName            string
	AccountNumber       string
	ExpectedSalaryMinor money.MinorUnits
	ExpectedSalaryDay   int16
}

func (r *SalaryAccountRepository) ListActiveReminderTargets(ctx context.Context) ([]ActiveSalaryReminderTarget, error) {
	rows, err := r.db.Query(ctx, `
		SELECT u.id, u.email, u.first_name, u.timezone, sa.currency_code,
		       sa.bank_name, sa.account_number, COALESCE(sa.expected_salary_minor, 0), sa.expected_salary_day
		FROM salary_accounts sa
		JOIN users u ON u.id = sa.user_id
		LEFT JOIN notification_preferences np ON np.user_id = u.id
		WHERE sa.status = 'ACTIVE'
		  AND sa.expected_salary_day IS NOT NULL
		  AND u.active = TRUE
		  AND COALESCE(np.email_payday_reminder, TRUE) = TRUE
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ActiveSalaryReminderTarget, 0)
	for rows.Next() {
		var t ActiveSalaryReminderTarget
		if err := rows.Scan(
			&t.UserID, &t.Email, &t.FirstName, &t.Timezone, &t.CurrencyCode,
			&t.BankName, &t.AccountNumber, &t.ExpectedSalaryMinor, &t.ExpectedSalaryDay,
		); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
