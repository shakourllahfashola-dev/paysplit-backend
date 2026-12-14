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

type AdminRepository struct {
	db DBTX
}

func NewAdminRepository(db DBTX) *AdminRepository {
	return &AdminRepository{db: db}
}

type PlatformVolumeStats struct {
	TotalSalaryPaidMinor      money.MinorUnits
	TotalVolumeProcessedMinor money.MinorUnits
	PendingTransfersCount     int64
	FailedTransfersCount      int64
	TotalWebhooksCount        int64
	FailedWebhooksCount       int64
}

func (r *AdminRepository) GetPlatformStats(ctx context.Context) (PlatformVolumeStats, error) {
	var s PlatformVolumeStats
	var salarySum, volSum int64
	err := r.db.QueryRow(ctx, `
		SELECT
			COALESCE((SELECT SUM(amount_minor) FROM salary_deposits), 0),
			COALESCE((SELECT SUM(total_allocated_minor) FROM split_executions), 0),
			(SELECT COUNT(*) FROM external_transfers WHERE status IN ('INITIATED', 'PENDING', 'RETRYING')),
			(SELECT COUNT(*) FROM external_transfers WHERE status = 'FAILED'),
			(SELECT COUNT(*) FROM webhook_events),
			(SELECT COUNT(*) FROM webhook_events WHERE status = 'FAILED')
	`).Scan(&salarySum, &volSum, &s.PendingTransfersCount, &s.FailedTransfersCount, &s.TotalWebhooksCount, &s.FailedWebhooksCount)
	s.TotalSalaryPaidMinor = money.MinorUnits(salarySum)
	s.TotalVolumeProcessedMinor = money.MinorUnits(volSum)
	return s, err
}

type RecentSalaryPayment struct {
	DepositID     uuid.UUID                  `json:"id"`
	UserID        uuid.UUID                  `json:"userId"`
	CustomerName  string                     `json:"customerName"`
	CustomerEmail string                     `json:"customerEmail"`
	SenderName    string                     `json:"senderName"`
	AmountMinor   money.MinorUnits           `json:"amountMinor"`
	CurrencyCode  string                     `json:"currencyCode"`
	Status        domain.SalaryDepositStatus `json:"status"`
	ReceivedAt    time.Time                  `json:"receivedAt"`
}

func (r *AdminRepository) ListRecentSalaryPayments(ctx context.Context, limit int) ([]RecentSalaryPayment, error) {
	rows, err := r.db.Query(ctx, `
		SELECT sd.id, u.id, TRIM(u.first_name || ' ' || u.last_name), u.email,
		       sd.sender_name, sd.amount_minor, sd.currency_code, sd.status, sd.received_at
		FROM salary_deposits sd
		JOIN users u ON u.id = sd.user_id
		ORDER BY sd.received_at DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RecentSalaryPayment, 0)
	for rows.Next() {
		var item RecentSalaryPayment
		var amt int64
		if err := rows.Scan(
			&item.DepositID, &item.UserID, &item.CustomerName, &item.CustomerEmail,
			&item.SenderName, &amt, &item.CurrencyCode, &item.Status, &item.ReceivedAt,
		); err != nil {
			return nil, err
		}
		item.AmountMinor = money.MinorUnits(amt)
		out = append(out, item)
	}
	return out, rows.Err()
}

type GlobalTransactionRow struct {
	ID              uuid.UUID
	ReferenceCode   string
	TransactionType domain.LedgerTransactionType
	Description     string
	Metadata        map[string]any
	AmountMinor     money.MinorUnits
	CurrencyCode    string
	CustomerID      *uuid.UUID
	CustomerEmail   *string
	CustomerName    *string
	TransferStatus  *domain.TransferStatus
	CreatedAt       time.Time
}

func (r *AdminRepository) ListGlobalTransactions(ctx context.Context, txType, status, search string, page, size int) ([]GlobalTransactionRow, int64, error) {
	where := []string{"lt.transaction_type <> 'SPLIT_PAYOUT_SETTLED'"}
	args := make([]any, 0, 6)
	idx := 1

	if t := strings.ToUpper(strings.TrimSpace(txType)); t != "" && t != "ALL" {
		switch t {
		case "SALARIES", "SALARY_DEPOSIT":
			where = append(where, "lt.transaction_type = 'SALARY_DEPOSIT'")
		case "WALLETS", "SPLIT_ALLOCATION", "WALLET_MOVE_TO_SALARY":
			where = append(where, "lt.transaction_type IN ('SPLIT_ALLOCATION', 'WALLET_MOVE_TO_SALARY')")
		case "PAYOUTS", "SPLIT_PAYOUT_HOLD":
			where = append(where, "lt.transaction_type = 'SPLIT_PAYOUT_HOLD'")
		case "REVERSALS", "SPLIT_PAYOUT_REVERSED":
			where = append(where, "lt.transaction_type = 'SPLIT_PAYOUT_REVERSED'")
		default:
			where = append(where, fmt.Sprintf("lt.transaction_type = $%d", idx))
			args = append(args, t)
			idx++
		}
	}

	if st := strings.ToUpper(strings.TrimSpace(status)); st != "" && st != "ALL" {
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

	if q := strings.TrimSpace(search); q != "" {
		like := "%" + q + "%"
		where = append(where, fmt.Sprintf(`(
			lt.reference_code ILIKE $%d OR
			lt.description ILIKE $%d OR
			COALESCE(u.email, '') ILIKE $%d OR
			COALESCE(u.first_name || ' ' || u.last_name, '') ILIKE $%d
		)`, idx, idx, idx, idx))
		args = append(args, like)
		idx++
	}

	whereClause := strings.Join(where, " AND ")
	fromJoin := `
		FROM ledger_transactions lt
		LEFT JOIN external_transfers et ON et.hold_ledger_transaction_id = lt.id
		LEFT JOIN LATERAL (
			SELECT la.user_id
			FROM ledger_entries le
			JOIN ledger_accounts la ON la.id = le.account_id
			WHERE le.transaction_id = lt.id AND la.user_id IS NOT NULL
			LIMIT 1
		) owner ON TRUE
		LEFT JOIN users u ON u.id = owner.user_id
	`

	var total int64
	if err := r.db.QueryRow(ctx, "SELECT COUNT(*) "+fromJoin+" WHERE "+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, size, page*size)
	rows, err := r.db.Query(ctx, fmt.Sprintf(`
		SELECT lt.id, lt.reference_code, lt.transaction_type, lt.description, lt.metadata,
		       COALESCE((SELECT MAX(amount_minor) FROM ledger_entries WHERE transaction_id = lt.id), 0),
		       COALESCE((SELECT MAX(currency_code) FROM ledger_entries WHERE transaction_id = lt.id), 'NGN'),
		       u.id, u.email, CASE WHEN u.id IS NOT NULL THEN TRIM(u.first_name || ' ' || u.last_name) ELSE NULL END,
		       et.status, lt.created_at
		%s
		WHERE %s
		ORDER BY lt.created_at DESC
		LIMIT $%d OFFSET $%d
	`, fromJoin, whereClause, idx, idx+1), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]GlobalTransactionRow, 0)
	for rows.Next() {
		var row GlobalTransactionRow
		var metaRaw []byte
		var amt int64
		var tStatus *string
		if err := rows.Scan(
			&row.ID, &row.ReferenceCode, &row.TransactionType, &row.Description, &metaRaw,
			&amt, &row.CurrencyCode, &row.CustomerID, &row.CustomerEmail, &row.CustomerName,
			&tStatus, &row.CreatedAt,
		); err != nil {
			return nil, 0, err
		}
		row.Metadata = unmarshalJSONMap(metaRaw)
		row.AmountMinor = money.MinorUnits(amt)
		if tStatus != nil {
			s := domain.TransferStatus(*tStatus)
			row.TransferStatus = &s
		}
		out = append(out, row)
	}
	return out, total, rows.Err()
}

type AdminTestPayInRow struct {
	domain.AdminTestPayIn
	TargetCustomerName  string
	TargetCustomerEmail string
	ExecutionStatus     *string
}

func (r *AdminRepository) GetTestPayInByIdempotencyKey(ctx context.Context, db DBTX, key string) (AdminTestPayInRow, error) {
	if db == nil {
		db = r.db
	}
	var row AdminTestPayInRow
	var amt int64
	err := db.QueryRow(ctx, `
		SELECT p.id, p.admin_user_id, p.target_user_id, p.salary_account_id, p.salary_deposit_id,
		       p.split_execution_id, p.idempotency_key, p.provider_reference, p.sender_name,
		       p.amount_minor, p.currency_code, p.trigger_auto_split, p.status, p.notes, p.created_at,
		       TRIM(u.first_name || ' ' || u.last_name), u.email, se.status
		FROM admin_test_payins p
		JOIN users u ON u.id = p.target_user_id
		LEFT JOIN split_executions se ON se.id = p.split_execution_id
		WHERE p.idempotency_key = $1
	`, key).Scan(
		&row.ID, &row.AdminUserID, &row.TargetUserID, &row.SalaryAccountID, &row.SalaryDepositID,
		&row.SplitExecutionID, &row.IdempotencyKey, &row.ProviderReference, &row.SenderName,
		&amt, &row.CurrencyCode, &row.TriggerAutoSplit, &row.Status, &row.Notes, &row.CreatedAt,
		&row.TargetCustomerName, &row.TargetCustomerEmail, &row.ExecutionStatus,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return AdminTestPayInRow{}, ErrNotFound
	}
	row.AmountMinor = money.MinorUnits(amt)
	return row, err
}

func (r *AdminRepository) CreateTestPayIn(ctx context.Context, db DBTX, p domain.AdminTestPayIn) (domain.AdminTestPayIn, error) {
	err := db.QueryRow(ctx, `
		INSERT INTO admin_test_payins (
			admin_user_id, target_user_id, salary_account_id, salary_deposit_id,
			split_execution_id, idempotency_key, provider_reference, sender_name,
			amount_minor, currency_code, trigger_auto_split, status, notes
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
		RETURNING id, created_at
	`, p.AdminUserID, p.TargetUserID, p.SalaryAccountID, p.SalaryDepositID,
		p.SplitExecutionID, p.IdempotencyKey, p.ProviderReference, p.SenderName,
		p.AmountMinor, p.CurrencyCode, p.TriggerAutoSplit, p.Status, p.Notes).
		Scan(&p.ID, &p.CreatedAt)
	return p, err
}

func (r *AdminRepository) UpdateTestPayInOutcome(ctx context.Context, db DBTX, id uuid.UUID, splitExecID *uuid.UUID, status string) error {
	if db == nil {
		db = r.db
	}
	_, err := db.Exec(ctx, `
		UPDATE admin_test_payins SET split_execution_id = COALESCE($2, split_execution_id), status = $3 WHERE id = $1
	`, id, splitExecID, status)
	return err
}

func (r *AdminRepository) ListTestPayIns(ctx context.Context, page, size int) ([]AdminTestPayInRow, int64, error) {
	var total int64
	if err := r.db.QueryRow(ctx, "SELECT COUNT(*) FROM admin_test_payins").Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := r.db.Query(ctx, `
		SELECT p.id, p.admin_user_id, p.target_user_id, p.salary_account_id, p.salary_deposit_id,
		       p.split_execution_id, p.idempotency_key, p.provider_reference, p.sender_name,
		       p.amount_minor, p.currency_code, p.trigger_auto_split, p.status, p.notes, p.created_at,
		       TRIM(u.first_name || ' ' || u.last_name), u.email, se.status
		FROM admin_test_payins p
		JOIN users u ON u.id = p.target_user_id
		LEFT JOIN split_executions se ON se.id = p.split_execution_id
		ORDER BY p.created_at DESC
		LIMIT $1 OFFSET $2
	`, size, page*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]AdminTestPayInRow, 0)
	for rows.Next() {
		var row AdminTestPayInRow
		var amt int64
		if err := rows.Scan(
			&row.ID, &row.AdminUserID, &row.TargetUserID, &row.SalaryAccountID, &row.SalaryDepositID,
			&row.SplitExecutionID, &row.IdempotencyKey, &row.ProviderReference, &row.SenderName,
			&amt, &row.CurrencyCode, &row.TriggerAutoSplit, &row.Status, &row.Notes, &row.CreatedAt,
			&row.TargetCustomerName, &row.TargetCustomerEmail, &row.ExecutionStatus,
		); err != nil {
			return nil, 0, err
		}
		row.AmountMinor = money.MinorUnits(amt)
		out = append(out, row)
	}
	return out, total, rows.Err()
}

func (r *AdminRepository) ListRecentWebhooks(ctx context.Context, limit int) ([]domain.WebhookEvent, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id, provider, provider_event_id, event_type, payload_hash, raw_payload,
		       status, error_message, received_at, processed_at
		FROM webhook_events
		ORDER BY received_at DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.WebhookEvent, 0)
	for rows.Next() {
		var w domain.WebhookEvent
		if err := rows.Scan(
			&w.ID, &w.Provider, &w.ProviderEventID, &w.EventType, &w.PayloadHash, &w.RawPayload,
			&w.Status, &w.ErrorMessage, &w.ReceivedAt, &w.ProcessedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}
