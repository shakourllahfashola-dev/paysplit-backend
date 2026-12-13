package postgres

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
)

var (
	ErrWalletNameExists   = errors.New("wallet name already exists")
	ErrBeneficiaryExists  = errors.New("beneficiary already exists")
)

type DestinationRepository struct {
	db DBTX
}

func NewDestinationRepository(db DBTX) *DestinationRepository {
	return &DestinationRepository{db: db}
}

const walletCols = `
	id, user_id, name, category, description, accent_color,
	target_amount_minor, ledger_account_id, archived, created_at, updated_at
`

func scanWallet(row pgx.Row) (domain.Wallet, error) {
	var w domain.Wallet
	err := row.Scan(
		&w.ID, &w.UserID, &w.Name, &w.Category, &w.Description, &w.AccentColor,
		&w.TargetAmountMinor, &w.LedgerAccountID, &w.Archived, &w.CreatedAt, &w.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Wallet{}, ErrNotFound
	}
	return w, err
}

func (r *DestinationRepository) CreateWallet(ctx context.Context, db DBTX, w domain.Wallet) (domain.Wallet, error) {
	if db == nil {
		db = r.db
	}
	created, err := scanWallet(db.QueryRow(ctx, `
		INSERT INTO wallets (id, user_id, name, category, description, accent_color, target_amount_minor, ledger_account_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING `+walletCols,
		w.ID, w.UserID, w.Name, w.Category, w.Description, w.AccentColor, w.TargetAmountMinor, w.LedgerAccountID,
	))
	if err != nil && isUniqueViolation(err) {
		return domain.Wallet{}, ErrWalletNameExists
	}
	return created, err
}

func (r *DestinationRepository) ListActiveWalletsByUser(ctx context.Context, db DBTX, userID uuid.UUID) ([]domain.Wallet, error) {
	if db == nil {
		db = r.db
	}
	rows, err := db.Query(ctx, `
		SELECT `+walletCols+`
		FROM wallets
		WHERE user_id = $1 AND archived = FALSE
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.Wallet, 0)
	for rows.Next() {
		w, err := scanWallet(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (r *DestinationRepository) GetWalletByIDForUser(ctx context.Context, db DBTX, userID, walletID uuid.UUID) (domain.Wallet, error) {
	if db == nil {
		db = r.db
	}
	return scanWallet(db.QueryRow(ctx, `
		SELECT `+walletCols+` FROM wallets WHERE id = $1 AND user_id = $2
	`, walletID, userID))
}

func (r *DestinationRepository) UpdateWallet(ctx context.Context, db DBTX, userID, walletID uuid.UUID, name string, category domain.WalletCategory, description *string, accentColor string, targetMinor *money.MinorUnits) (domain.Wallet, error) {
	if db == nil {
		db = r.db
	}
	updated, err := scanWallet(db.QueryRow(ctx, `
		UPDATE wallets
		SET name = $3, category = $4, description = $5, accent_color = $6, target_amount_minor = $7, updated_at = NOW()
		WHERE id = $1 AND user_id = $2 AND archived = FALSE
		RETURNING `+walletCols,
		walletID, userID, name, category, description, accentColor, targetMinor,
	))
	if err != nil && isUniqueViolation(err) {
		return domain.Wallet{}, ErrWalletNameExists
	}
	return updated, err
}

func (r *DestinationRepository) ArchiveWallet(ctx context.Context, db DBTX, userID, walletID uuid.UUID) error {
	if db == nil {
		db = r.db
	}
	tag, err := db.Exec(ctx, `
		UPDATE wallets SET archived = TRUE, updated_at = NOW()
		WHERE id = $1 AND user_id = $2 AND archived = FALSE
	`, walletID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *DestinationRepository) GetWalletFlows(ctx context.Context, ledgerAccountID uuid.UUID) (allocated money.MinorUnits, movedBack money.MinorUnits, err error) {
	var inVal, outVal int64
	err = r.db.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN direction = 'CREDIT' THEN amount_minor ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN direction = 'DEBIT' THEN amount_minor ELSE 0 END), 0)
		FROM ledger_entries
		WHERE account_id = $1
	`, ledgerAccountID).Scan(&inVal, &outVal)
	return money.MinorUnits(inVal), money.MinorUnits(outVal), err
}

const beneficiaryCols = `
	id, user_id, name, bank_code, bank_name, account_number, account_name,
	category, narration, provider_recipient_code, status, created_at, updated_at
`

func scanBeneficiary(row pgx.Row) (domain.Beneficiary, error) {
	var b domain.Beneficiary
	err := row.Scan(
		&b.ID, &b.UserID, &b.Name, &b.BankCode, &b.BankName, &b.AccountNumber, &b.AccountName,
		&b.Category, &b.Narration, &b.ProviderRecipientCode, &b.Status, &b.CreatedAt, &b.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Beneficiary{}, ErrNotFound
	}
	return b, err
}

func (r *DestinationRepository) CreateBeneficiary(ctx context.Context, db DBTX, b domain.Beneficiary) (domain.Beneficiary, error) {
	if db == nil {
		db = r.db
	}
	created, err := scanBeneficiary(db.QueryRow(ctx, `
		INSERT INTO beneficiaries (user_id, name, bank_code, bank_name, account_number, account_name, category, narration, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'ACTIVE')
		RETURNING `+beneficiaryCols,
		b.UserID, b.Name, b.BankCode, b.BankName, b.AccountNumber, b.AccountName, b.Category, b.Narration,
	))
	if err != nil && isUniqueViolation(err) {
		return domain.Beneficiary{}, ErrBeneficiaryExists
	}
	return created, err
}

func (r *DestinationRepository) ListBeneficiariesByUser(ctx context.Context, db DBTX, userID uuid.UUID) ([]domain.Beneficiary, error) {
	if db == nil {
		db = r.db
	}
	rows, err := db.Query(ctx, `
		SELECT `+beneficiaryCols+`
		FROM beneficiaries
		WHERE user_id = $1 AND status <> 'DELETED'
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.Beneficiary, 0)
	for rows.Next() {
		b, err := scanBeneficiary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (r *DestinationRepository) GetBeneficiaryByIDForUser(ctx context.Context, db DBTX, userID, beneficiaryID uuid.UUID) (domain.Beneficiary, error) {
	if db == nil {
		db = r.db
	}
	return scanBeneficiary(db.QueryRow(ctx, `
		SELECT `+beneficiaryCols+` FROM beneficiaries WHERE id = $1 AND user_id = $2
	`, beneficiaryID, userID))
}

func (r *DestinationRepository) UpdateBeneficiary(ctx context.Context, db DBTX, userID, beneficiaryID uuid.UUID, name *string, category string, narration *string, status domain.BeneficiaryStatus) (domain.Beneficiary, error) {
	if db == nil {
		db = r.db
	}
	return scanBeneficiary(db.QueryRow(ctx, `
		UPDATE beneficiaries
		SET name = COALESCE($3, name),
		    category = $4,
		    narration = $5,
		    status = $6,
		    updated_at = NOW()
		WHERE id = $1 AND user_id = $2 AND status <> 'DELETED'
		RETURNING `+beneficiaryCols,
		beneficiaryID, userID, name, category, narration, status,
	))
}

func (r *DestinationRepository) UpdateBeneficiaryRecipientCode(ctx context.Context, db DBTX, beneficiaryID uuid.UUID, recipientCode string) error {
	if db == nil {
		db = r.db
	}
	_, err := db.Exec(ctx, `
		UPDATE beneficiaries SET provider_recipient_code = $2, updated_at = NOW() WHERE id = $1
	`, beneficiaryID, recipientCode)
	return err
}

func (r *DestinationRepository) SoftDeleteBeneficiary(ctx context.Context, db DBTX, userID, beneficiaryID uuid.UUID) error {
	if db == nil {
		db = r.db
	}
	tag, err := db.Exec(ctx, `
		UPDATE beneficiaries SET status = 'DELETED', updated_at = NOW()
		WHERE id = $1 AND user_id = $2 AND status <> 'DELETED'
	`, beneficiaryID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *DestinationRepository) ListTransfersForBeneficiary(ctx context.Context, userID, beneficiaryID uuid.UUID, page, size int) ([]domain.ExternalTransfer, int64, error) {
	var total int64
	if err := r.db.QueryRow(ctx, `
		SELECT COUNT(*) FROM external_transfers WHERE user_id = $1 AND beneficiary_id = $2
	`, userID, beneficiaryID).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := r.db.Query(ctx, `
		SELECT id, user_id, execution_id, execution_item_id, beneficiary_id, idempotency_key,
		       provider_name, provider_reference, bank_code, bank_name, account_number_snapshot,
		       account_name_snapshot, narration, amount_minor, currency_code, status, attempt_count,
		       gateway_message, hold_ledger_transaction_id, final_ledger_transaction_id,
		       last_checked_at, settled_at, created_at, updated_at
		FROM external_transfers
		WHERE user_id = $1 AND beneficiary_id = $2
		ORDER BY created_at DESC
		LIMIT $3 OFFSET $4
	`, userID, beneficiaryID, size, page*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]domain.ExternalTransfer, 0)
	for rows.Next() {
		t, err := scanExternalTransfer(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, t)
	}
	return out, total, rows.Err()
}

func (r *DestinationRepository) GetBeneficiaryTotalAllocated(ctx context.Context, userID, beneficiaryID uuid.UUID) (money.MinorUnits, error) {
	var sum int64
	err := r.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount_minor), 0)
		FROM external_transfers
		WHERE user_id = $1 AND beneficiary_id = $2 AND status IN ('INITIATED', 'PENDING', 'RETRYING', 'SUCCESS')
	`, userID, beneficiaryID).Scan(&sum)
	return money.MinorUnits(sum), err
}
