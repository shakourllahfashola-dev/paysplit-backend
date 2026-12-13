package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
)

type LedgerRepository struct {
	db DBTX
}

func NewLedgerRepository(db DBTX) *LedgerRepository {
	return &LedgerRepository{db: db}
}

func (r *LedgerRepository) EnsureSystemAccount(ctx context.Context, db DBTX, accountType domain.LedgerAccountType, currency string) (domain.LedgerAccount, error) {
	if db == nil {
		db = r.db
	}
	var acc domain.LedgerAccount
	err := db.QueryRow(ctx, `
		INSERT INTO ledger_accounts (user_id, account_type, currency_code, allow_negative)
		VALUES (NULL, $1, $2, TRUE)
		ON CONFLICT (account_type, currency_code) WHERE user_id IS NULL
		DO UPDATE SET account_type = EXCLUDED.account_type
		RETURNING id, user_id, account_type, reference_id, currency_code, allow_negative, created_at
	`, accountType, currency).Scan(
		&acc.ID, &acc.UserID, &acc.AccountType, &acc.ReferenceID, &acc.CurrencyCode, &acc.AllowNegative, &acc.CreatedAt,
	)
	return acc, err
}

func (r *LedgerRepository) EnsureUserAccount(ctx context.Context, db DBTX, userID uuid.UUID, accountType domain.LedgerAccountType, currency string) (domain.LedgerAccount, error) {
	if db == nil {
		db = r.db
	}
	var acc domain.LedgerAccount
	err := db.QueryRow(ctx, `
		SELECT id, user_id, account_type, reference_id, currency_code, allow_negative, created_at
		FROM ledger_accounts
		WHERE user_id = $1 AND account_type = $2 AND currency_code = $3
	`, userID, accountType, currency).Scan(
		&acc.ID, &acc.UserID, &acc.AccountType, &acc.ReferenceID, &acc.CurrencyCode, &acc.AllowNegative, &acc.CreatedAt,
	)
	if err == nil {
		return acc, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.LedgerAccount{}, err
	}

	err = db.QueryRow(ctx, `
		INSERT INTO ledger_accounts (user_id, account_type, currency_code, allow_negative)
		VALUES ($1, $2, $3, FALSE)
		ON CONFLICT DO NOTHING
		RETURNING id, user_id, account_type, reference_id, currency_code, allow_negative, created_at
	`, userID, accountType, currency).Scan(
		&acc.ID, &acc.UserID, &acc.AccountType, &acc.ReferenceID, &acc.CurrencyCode, &acc.AllowNegative, &acc.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return r.EnsureUserAccount(ctx, db, userID, accountType, currency)
	}
	return acc, err
}

func (r *LedgerRepository) CreateWalletLedgerAccount(ctx context.Context, db DBTX, userID, walletID uuid.UUID, currency string) (domain.LedgerAccount, error) {
	if db == nil {
		db = r.db
	}
	var acc domain.LedgerAccount
	err := db.QueryRow(ctx, `
		INSERT INTO ledger_accounts (user_id, account_type, reference_id, currency_code, allow_negative)
		VALUES ($1, 'USER_WALLET', $2, $3, FALSE)
		RETURNING id, user_id, account_type, reference_id, currency_code, allow_negative, created_at
	`, userID, walletID, currency).Scan(
		&acc.ID, &acc.UserID, &acc.AccountType, &acc.ReferenceID, &acc.CurrencyCode, &acc.AllowNegative, &acc.CreatedAt,
	)
	return acc, err
}

func (r *LedgerRepository) LockAccountsForUpdate(ctx context.Context, db DBTX, sortedIDs []uuid.UUID) (map[uuid.UUID]domain.LedgerAccount, error) {
	result := make(map[uuid.UUID]domain.LedgerAccount, len(sortedIDs))
	for _, id := range sortedIDs {
		var acc domain.LedgerAccount
		err := db.QueryRow(ctx, `
			SELECT id, user_id, account_type, reference_id, currency_code, allow_negative, created_at
			FROM ledger_accounts
			WHERE id = $1
			FOR UPDATE
		`, id).Scan(
			&acc.ID, &acc.UserID, &acc.AccountType, &acc.ReferenceID, &acc.CurrencyCode, &acc.AllowNegative, &acc.CreatedAt,
		)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, ErrNotFound
			}
			return nil, err
		}
		result[id] = acc
	}
	return result, nil
}

func (r *LedgerRepository) GetAccountBalance(ctx context.Context, db DBTX, accountID uuid.UUID) (money.MinorUnits, error) {
	if db == nil {
		db = r.db
	}
	var bal int64
	err := db.QueryRow(ctx, `
		SELECT COALESCE(SUM(CASE WHEN direction = 'CREDIT' THEN amount_minor ELSE -amount_minor END), 0)
		FROM ledger_entries
		WHERE account_id = $1
	`, accountID).Scan(&bal)
	return money.MinorUnits(bal), err
}

func (r *LedgerRepository) GetBalancesByAccountIDs(ctx context.Context, db DBTX, accountIDs []uuid.UUID) (map[uuid.UUID]money.MinorUnits, error) {
	if db == nil {
		db = r.db
	}
	out := make(map[uuid.UUID]money.MinorUnits, len(accountIDs))
	if len(accountIDs) == 0 {
		return out, nil
	}
	rows, err := db.Query(ctx, `
		SELECT account_id, COALESCE(SUM(CASE WHEN direction = 'CREDIT' THEN amount_minor ELSE -amount_minor END), 0)
		FROM ledger_entries
		WHERE account_id = ANY($1)
		GROUP BY account_id
	`, accountIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var bal int64
		if err := rows.Scan(&id, &bal); err != nil {
			return nil, err
		}
		out[id] = money.MinorUnits(bal)
	}
	return out, rows.Err()
}

func (r *LedgerRepository) GetTransactionByIdempotencyKey(ctx context.Context, db DBTX, key string) (domain.LedgerTransaction, error) {
	if db == nil {
		db = r.db
	}
	var tx domain.LedgerTransaction
	var metaRaw []byte
	err := db.QueryRow(ctx, `
		SELECT id, idempotency_key, transaction_type, description, reference_code, metadata, created_at
		FROM ledger_transactions
		WHERE idempotency_key = $1
	`, key).Scan(&tx.ID, &tx.IdempotencyKey, &tx.TransactionType, &tx.Description, &tx.ReferenceCode, &metaRaw, &tx.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.LedgerTransaction{}, ErrNotFound
	}
	tx.Metadata = unmarshalJSONMap(metaRaw)
	return tx, err
}

func (r *LedgerRepository) GetTransactionByID(ctx context.Context, db DBTX, id uuid.UUID) (domain.LedgerTransaction, error) {
	if db == nil {
		db = r.db
	}
	var tx domain.LedgerTransaction
	var metaRaw []byte
	err := db.QueryRow(ctx, `
		SELECT id, idempotency_key, transaction_type, description, reference_code, metadata, created_at
		FROM ledger_transactions
		WHERE id = $1
	`, id).Scan(&tx.ID, &tx.IdempotencyKey, &tx.TransactionType, &tx.Description, &tx.ReferenceCode, &metaRaw, &tx.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.LedgerTransaction{}, ErrNotFound
	}
	tx.Metadata = unmarshalJSONMap(metaRaw)
	return tx, err
}

func (r *LedgerRepository) InsertTransaction(ctx context.Context, db DBTX, lt domain.LedgerTransaction, entries []domain.LedgerEntry) (domain.LedgerTransaction, error) {
	var metaRaw []byte
	err := db.QueryRow(ctx, `
		INSERT INTO ledger_transactions (idempotency_key, transaction_type, description, reference_code, metadata)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, idempotency_key, transaction_type, description, reference_code, metadata, created_at
	`, lt.IdempotencyKey, lt.TransactionType, lt.Description, lt.ReferenceCode, marshalJSONMap(lt.Metadata)).
		Scan(&lt.ID, &lt.IdempotencyKey, &lt.TransactionType, &lt.Description, &lt.ReferenceCode, &metaRaw, &lt.CreatedAt)
	if err != nil {
		return domain.LedgerTransaction{}, err
	}
	lt.Metadata = unmarshalJSONMap(metaRaw)

	for _, e := range entries {
		if _, err := db.Exec(ctx, `
			INSERT INTO ledger_entries (transaction_id, account_id, direction, amount_minor, currency_code)
			VALUES ($1, $2, $3, $4, $5)
		`, lt.ID, e.AccountID, e.Direction, e.AmountMinor, e.CurrencyCode); err != nil {
			return domain.LedgerTransaction{}, err
		}
	}
	return lt, nil
}

type LedgerEntryDetail struct {
	ID           uuid.UUID
	AccountID    uuid.UUID
	AccountType  domain.LedgerAccountType
	Direction    domain.LedgerDirection
	AmountMinor  money.MinorUnits
	CurrencyCode string
	CreatedAt    time.Time
}

func (r *LedgerRepository) ListEntriesByTransactionID(ctx context.Context, txID uuid.UUID) ([]LedgerEntryDetail, error) {
	rows, err := r.db.Query(ctx, `
		SELECT le.id, le.account_id, la.account_type, le.direction, le.amount_minor, le.currency_code, le.created_at
		FROM ledger_entries le
		JOIN ledger_accounts la ON la.id = le.account_id
		WHERE le.transaction_id = $1
		ORDER BY le.created_at ASC, le.id ASC
	`, txID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]LedgerEntryDetail, 0)
	for rows.Next() {
		var d LedgerEntryDetail
		if err := rows.Scan(&d.ID, &d.AccountID, &d.AccountType, &d.Direction, &d.AmountMinor, &d.CurrencyCode, &d.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

type UserTransactionRow struct {
	ID              uuid.UUID
	ReferenceCode   string
	TransactionType domain.LedgerTransactionType
	Description     string
	Metadata        map[string]any
	AmountMinor     money.MinorUnits
	CurrencyCode    string
	CreatedAt       time.Time
	TransferStatus  *domain.TransferStatus
	ProviderRef     *string
	GatewayMessage  *string
}

type TransactionFilter struct {
	Scope  string
	Status string
	Search string
	From   *time.Time
	To     *time.Time
}

type TransactionTotals struct {
	TotalInflowMinor  money.MinorUnits
	TotalOutflowMinor money.MinorUnits
	NetMinor          money.MinorUnits
}

func buildUserTransactionWhere(userID uuid.UUID, f TransactionFilter) (string, []any) {
	where := []string{
		`EXISTS (SELECT 1 FROM ledger_entries le JOIN ledger_accounts la ON la.id = le.account_id WHERE le.transaction_id = lt.id AND la.user_id = $1)`,
		`lt.transaction_type <> 'SPLIT_PAYOUT_SETTLED'`,
	}
	args := []any{userID}
	idx := 2

	switch strings.ToUpper(strings.TrimSpace(f.Scope)) {
	case "SALARY":
		where = append(where, "lt.transaction_type IN ('SALARY_DEPOSIT', 'WALLET_MOVE_TO_SALARY', 'SPLIT_PAYOUT_REVERSED')")
	case "WALLET":
		where = append(where, "lt.transaction_type IN ('SPLIT_ALLOCATION', 'WALLET_MOVE_TO_SALARY')")
	case "BENEFICIARY":
		where = append(where, "lt.transaction_type IN ('SPLIT_PAYOUT_HOLD', 'SPLIT_PAYOUT_REVERSED')")
	}

	if st := strings.ToUpper(strings.TrimSpace(f.Status)); st != "" && st != "ALL" {
		switch st {
		case "COMPLETED", "SUCCESS":
			where = append(where, "(et.id IS NULL OR et.status = 'SUCCESS')")
		case "PENDING", "IN_PROGRESS", "INITIATED":
			where = append(where, "et.status IN ('INITIATED', 'PENDING', 'RETRYING')")
		case "FAILED":
			where = append(where, "et.status = 'FAILED'")
		case "REVERSED":
			where = append(where, "(et.status = 'REVERSED' OR lt.transaction_type = 'SPLIT_PAYOUT_REVERSED')")
		}
	}

	if q := strings.TrimSpace(f.Search); q != "" {
		like := "%" + q + "%"
		where = append(where, fmt.Sprintf("(lt.description ILIKE $%d OR lt.reference_code ILIKE $%d OR COALESCE(lt.metadata->>'destinationName','') ILIKE $%d OR COALESCE(lt.metadata->>'walletName','') ILIKE $%d)", idx, idx, idx, idx))
		args = append(args, like)
		idx++
	}
	if f.From != nil {
		where = append(where, fmt.Sprintf("lt.created_at >= $%d", idx))
		args = append(args, *f.From)
		idx++
	}
	if f.To != nil {
		where = append(where, fmt.Sprintf("lt.created_at < $%d", idx))
		args = append(args, *f.To)
		idx++
	}
	return strings.Join(where, " AND "), args
}

func (r *LedgerRepository) ListUserTransactions(ctx context.Context, userID uuid.UUID, f TransactionFilter, page, size int) ([]UserTransactionRow, int64, TransactionTotals, error) {
	whereClause, args := buildUserTransactionWhere(userID, f)
	fromJoin := `
		FROM ledger_transactions lt
		LEFT JOIN external_transfers et ON et.hold_ledger_transaction_id = lt.id
	`

	var total int64
	var inflow, outflow int64
	sumQuery := `
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN lt.transaction_type IN ('SALARY_DEPOSIT', 'SPLIT_PAYOUT_REVERSED') THEN amt.amount_minor ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN lt.transaction_type IN ('SPLIT_ALLOCATION', 'SPLIT_PAYOUT_HOLD', 'WALLET_MOVE_TO_SALARY') THEN amt.amount_minor ELSE 0 END), 0)
		` + fromJoin + `
		CROSS JOIN LATERAL (
			SELECT COALESCE(MAX(amount_minor), 0) AS amount_minor
			FROM ledger_entries WHERE transaction_id = lt.id
		) amt
		WHERE ` + whereClause

	if err := r.db.QueryRow(ctx, sumQuery, args...).Scan(&total, &inflow, &outflow); err != nil {
		return nil, 0, TransactionTotals{}, err
	}

	totals := TransactionTotals{
		TotalInflowMinor:  money.MinorUnits(inflow),
		TotalOutflowMinor: money.MinorUnits(outflow),
		NetMinor:          money.MinorUnits(inflow - outflow),
	}

	limitIdx := len(args) + 1
	offsetIdx := len(args) + 2
	listArgs := append(append([]any{}, args...), size, page*size)

	listQuery := fmt.Sprintf(`
		SELECT lt.id, lt.reference_code, lt.transaction_type, lt.description, lt.metadata,
		       COALESCE((SELECT MAX(amount_minor) FROM ledger_entries WHERE transaction_id = lt.id), 0) AS amount_minor,
		       COALESCE((SELECT MAX(currency_code) FROM ledger_entries WHERE transaction_id = lt.id), 'NGN') AS currency_code,
		       lt.created_at, et.status, et.provider_reference, et.gateway_message
		%s
		WHERE %s
		ORDER BY lt.created_at DESC
		LIMIT $%d OFFSET $%d
	`, fromJoin, whereClause, limitIdx, offsetIdx)

	rows, err := r.db.Query(ctx, listQuery, listArgs...)
	if err != nil {
		return nil, 0, TransactionTotals{}, err
	}
	defer rows.Close()

	out := make([]UserTransactionRow, 0)
	for rows.Next() {
		var row UserTransactionRow
		var metaRaw []byte
		var amt int64
		var tStatus *string
		if err := rows.Scan(
			&row.ID, &row.ReferenceCode, &row.TransactionType, &row.Description, &metaRaw,
			&amt, &row.CurrencyCode, &row.CreatedAt, &tStatus, &row.ProviderRef, &row.GatewayMessage,
		); err != nil {
			return nil, 0, TransactionTotals{}, err
		}
		row.Metadata = unmarshalJSONMap(metaRaw)
		row.AmountMinor = money.MinorUnits(amt)
		if tStatus != nil {
			s := domain.TransferStatus(*tStatus)
			row.TransferStatus = &s
		}
		out = append(out, row)
	}
	return out, total, totals, rows.Err()
}

func (r *LedgerRepository) UserOwnsTransaction(ctx context.Context, userID, txID uuid.UUID) (bool, error) {
	var ok bool
	err := r.db.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM ledger_entries le
			JOIN ledger_accounts la ON la.id = le.account_id
			WHERE le.transaction_id = $1 AND la.user_id = $2
		)
	`, txID, userID).Scan(&ok)
	return ok, err
}

type WalletActivityRow struct {
	TransactionID   uuid.UUID
	ReferenceCode   string
	TransactionType domain.LedgerTransactionType
	Direction       domain.LedgerDirection
	Description     string
	WalletID        *uuid.UUID
	WalletName      string
	AmountMinor     money.MinorUnits
	CurrencyCode    string
	CreatedAt       time.Time
}

func (r *LedgerRepository) ListWalletActivity(ctx context.Context, userID uuid.UUID, walletID *uuid.UUID, direction, search string, page, size int) ([]WalletActivityRow, int64, error) {
	where := []string{
		"la.user_id = $1",
		"la.account_type = 'USER_WALLET'",
	}
	args := []any{userID}
	idx := 2

	if walletID != nil {
		where = append(where, fmt.Sprintf("w.id = $%d", idx))
		args = append(args, *walletID)
		idx++
	}

	switch strings.ToUpper(strings.TrimSpace(direction)) {
	case "IN", "CREDIT":
		where = append(where, "le.direction = 'CREDIT'")
	case "OUT", "DEBIT":
		where = append(where, "le.direction = 'DEBIT'")
	}

	if q := strings.TrimSpace(search); q != "" {
		like := "%" + q + "%"
		where = append(where, fmt.Sprintf("(lt.description ILIKE $%d OR lt.reference_code ILIKE $%d OR w.name ILIKE $%d)", idx, idx, idx))
		args = append(args, like)
		idx++
	}

	whereClause := strings.Join(where, " AND ")
	fromJoin := `
		FROM ledger_entries le
		JOIN ledger_transactions lt ON lt.id = le.transaction_id
		JOIN ledger_accounts la ON la.id = le.account_id
		JOIN wallets w ON w.ledger_account_id = la.id
	`

	var total int64
	if err := r.db.QueryRow(ctx, "SELECT COUNT(*) "+fromJoin+" WHERE "+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limitIdx := idx
	offsetIdx := idx + 1
	listArgs := append(append([]any{}, args...), size, page*size)

	rows, err := r.db.Query(ctx, fmt.Sprintf(`
		SELECT lt.id, lt.reference_code, lt.transaction_type, le.direction,
		       lt.description, w.id, w.name, le.amount_minor, le.currency_code, lt.created_at
		%s
		WHERE %s
		ORDER BY lt.created_at DESC
		LIMIT $%d OFFSET $%d
	`, fromJoin, whereClause, limitIdx, offsetIdx), listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]WalletActivityRow, 0)
	for rows.Next() {
		var row WalletActivityRow
		var amt int64
		if err := rows.Scan(
			&row.TransactionID, &row.ReferenceCode, &row.TransactionType, &row.Direction,
			&row.Description, &row.WalletID, &row.WalletName, &amt, &row.CurrencyCode, &row.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		row.AmountMinor = money.MinorUnits(amt)
		out = append(out, row)
	}
	return out, total, rows.Err()
}

type MonthlyCashFlowPoint struct {
	MonthKey         string
	WalletInflow     money.MinorUnits
	BeneficiaryOut   money.MinorUnits
	SalaryInflow     money.MinorUnits
}

func (r *LedgerRepository) GetMonthlyCashFlow(ctx context.Context, userID uuid.UUID, startUTC time.Time) ([]MonthlyCashFlowPoint, error) {
	rows, err := r.db.Query(ctx, `
		SELECT
			TO_CHAR(date_trunc('month', lt.created_at AT TIME ZONE 'UTC'), 'YYYY-MM') AS ym,
			COALESCE(SUM(CASE WHEN lt.transaction_type = 'SPLIT_ALLOCATION' THEN amt.amount_minor ELSE 0 END), 0) AS wallet_inflow,
			COALESCE(SUM(CASE WHEN lt.transaction_type = 'SPLIT_PAYOUT_HOLD' THEN amt.amount_minor ELSE 0 END), 0) AS beneficiary_out,
			COALESCE(SUM(CASE WHEN lt.transaction_type = 'SALARY_DEPOSIT' THEN amt.amount_minor ELSE 0 END), 0) AS salary_inflow
		FROM ledger_transactions lt
		CROSS JOIN LATERAL (
			SELECT COALESCE(MAX(amount_minor), 0) AS amount_minor
			FROM ledger_entries WHERE transaction_id = lt.id
		) amt
		WHERE lt.created_at >= $2
		  AND EXISTS (
			SELECT 1 FROM ledger_entries le
			JOIN ledger_accounts la ON la.id = le.account_id
			WHERE le.transaction_id = lt.id AND la.user_id = $1
		  )
		GROUP BY ym
		ORDER BY ym ASC
	`, userID, startUTC)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]MonthlyCashFlowPoint, 0)
	for rows.Next() {
		var p MonthlyCashFlowPoint
		var w, b, s int64
		if err := rows.Scan(&p.MonthKey, &w, &b, &s); err != nil {
			return nil, err
		}
		p.WalletInflow = money.MinorUnits(w)
		p.BeneficiaryOut = money.MinorUnits(b)
		p.SalaryInflow = money.MinorUnits(s)
		out = append(out, p)
	}
	return out, rows.Err()
}
