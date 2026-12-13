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

var (
	ErrRuleExistsForDest = errors.New("split rule already exists for destination")
	ErrDuplicateWebhook  = errors.New("duplicate webhook event")
)

type SplitRepository struct {
	db DBTX
}

func NewSplitRepository(db DBTX) *SplitRepository {
	return &SplitRepository{db: db}
}

const ruleCols = `
	id, user_id, name, destination_type, destination_id, allocation_type,
	fixed_amount_minor, percentage_bps, priority, status, currency_code,
	created_at, updated_at, deleted_at
`

func scanRule(row pgx.Row) (domain.SplitRule, error) {
	var r domain.SplitRule
	err := row.Scan(
		&r.ID, &r.UserID, &r.Name, &r.DestinationType, &r.DestinationID, &r.AllocationType,
		&r.FixedAmountMinor, &r.PercentageBPS, &r.Priority, &r.Status, &r.CurrencyCode,
		&r.CreatedAt, &r.UpdatedAt, &r.DeletedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SplitRule{}, ErrNotFound
	}
	return r, err
}

func (r *SplitRepository) CreateRule(ctx context.Context, db DBTX, rule domain.SplitRule) (domain.SplitRule, error) {
	if db == nil {
		db = r.db
	}
	created, err := scanRule(db.QueryRow(ctx, `
		INSERT INTO split_rules (
			user_id, name, destination_type, destination_id, allocation_type,
			fixed_amount_minor, percentage_bps, priority, status, currency_code
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING `+ruleCols,
		rule.UserID, rule.Name, rule.DestinationType, rule.DestinationID, rule.AllocationType,
		rule.FixedAmountMinor, rule.PercentageBPS, rule.Priority, rule.Status, rule.CurrencyCode,
	))
	if err != nil && isUniqueViolation(err) {
		return domain.SplitRule{}, ErrRuleExistsForDest
	}
	return created, err
}

func (r *SplitRepository) GetRuleByIDForUser(ctx context.Context, db DBTX, userID, ruleID uuid.UUID) (domain.SplitRule, error) {
	if db == nil {
		db = r.db
	}
	return scanRule(db.QueryRow(ctx, `
		SELECT `+ruleCols+` FROM split_rules WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL
	`, ruleID, userID))
}

func (r *SplitRepository) GetRuleByDestination(ctx context.Context, db DBTX, userID uuid.UUID, destType domain.DestinationType, destID uuid.UUID) (domain.SplitRule, error) {
	if db == nil {
		db = r.db
	}
	return scanRule(db.QueryRow(ctx, `
		SELECT `+ruleCols+`
		FROM split_rules
		WHERE user_id = $1 AND destination_type = $2 AND destination_id = $3 AND deleted_at IS NULL
	`, userID, destType, destID))
}

func (r *SplitRepository) ListRulesByUser(ctx context.Context, db DBTX, userID uuid.UUID, status, search string) ([]domain.SplitRule, error) {
	if db == nil {
		db = r.db
	}
	where := []string{"user_id = $1", "deleted_at IS NULL"}
	args := []any{userID}
	idx := 2

	if st := strings.ToUpper(strings.TrimSpace(status)); st != "" && st != "ALL" {
		where = append(where, fmt.Sprintf("status = $%d", idx))
		args = append(args, st)
		idx++
	}
	if q := strings.TrimSpace(search); q != "" {
		where = append(where, fmt.Sprintf("name ILIKE $%d", idx))
		args = append(args, "%"+q+"%")
		idx++
	}

	rows, err := db.Query(ctx, fmt.Sprintf(`
		SELECT %s FROM split_rules
		WHERE %s
		ORDER BY priority ASC, created_at ASC
	`, ruleCols, strings.Join(where, " AND ")), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.SplitRule, 0)
	for rows.Next() {
		rule, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rule)
	}
	return out, rows.Err()
}

func (r *SplitRepository) UpdateRule(ctx context.Context, db DBTX, rule domain.SplitRule) (domain.SplitRule, error) {
	if db == nil {
		db = r.db
	}
	return scanRule(db.QueryRow(ctx, `
		UPDATE split_rules
		SET name = $3, allocation_type = $4, fixed_amount_minor = $5, percentage_bps = $6,
		    priority = $7, status = $8, updated_at = NOW()
		WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL
		RETURNING `+ruleCols,
		rule.ID, rule.UserID, rule.Name, rule.AllocationType, rule.FixedAmountMinor,
		rule.PercentageBPS, rule.Priority, rule.Status,
	))
}

func (r *SplitRepository) UpdateRuleStatus(ctx context.Context, db DBTX, userID, ruleID uuid.UUID, status domain.SplitRuleStatus) (domain.SplitRule, error) {
	if db == nil {
		db = r.db
	}
	return scanRule(db.QueryRow(ctx, `
		UPDATE split_rules SET status = $3, updated_at = NOW()
		WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL
		RETURNING `+ruleCols, ruleID, userID, status))
}

func (r *SplitRepository) SoftDeleteRule(ctx context.Context, db DBTX, userID, ruleID uuid.UUID) error {
	if db == nil {
		db = r.db
	}
	tag, err := db.Exec(ctx, `
		UPDATE split_rules SET deleted_at = NOW(), updated_at = NOW()
		WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL
	`, ruleID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *SplitRepository) MonthlyAllocatedByRule(ctx context.Context, userID uuid.UUID, monthStartUTC time.Time) (map[uuid.UUID]money.MinorUnits, error) {
	rows, err := r.db.Query(ctx, `
		SELECT sei.split_rule_id, COALESCE(SUM(sei.allocated_amount_minor), 0)
		FROM split_execution_items sei
		JOIN split_executions se ON se.id = sei.execution_id
		WHERE se.user_id = $1
		  AND sei.split_rule_id IS NOT NULL
		  AND sei.status IN ('COMPLETED', 'PENDING_TRANSFER', 'RETRYING')
		  AND sei.created_at >= $2
		GROUP BY sei.split_rule_id
	`, userID, monthStartUTC)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[uuid.UUID]money.MinorUnits)
	for rows.Next() {
		var ruleID uuid.UUID
		var sum int64
		if err := rows.Scan(&ruleID, &sum); err != nil {
			return nil, err
		}
		out[ruleID] = money.MinorUnits(sum)
	}
	return out, rows.Err()
}

const depositCols = `
	id, user_id, salary_account_id, provider_name, provider_reference,
	sender_name, amount_minor, unallocated_amount_minor, currency_code,
	ledger_transaction_id, status, received_at, created_at, updated_at
`

func scanDeposit(row pgx.Row) (domain.SalaryDeposit, error) {
	var d domain.SalaryDeposit
	err := row.Scan(
		&d.ID, &d.UserID, &d.SalaryAccountID, &d.ProviderName, &d.ProviderReference,
		&d.SenderName, &d.AmountMinor, &d.UnallocatedAmountMinor, &d.CurrencyCode,
		&d.LedgerTransactionID, &d.Status, &d.ReceivedAt, &d.CreatedAt, &d.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SalaryDeposit{}, ErrNotFound
	}
	return d, err
}

func (r *SplitRepository) CreateDeposit(ctx context.Context, db DBTX, d domain.SalaryDeposit) (domain.SalaryDeposit, error) {
	if db == nil {
		db = r.db
	}
	return scanDeposit(db.QueryRow(ctx, `
		INSERT INTO salary_deposits (
			user_id, salary_account_id, provider_name, provider_reference,
			sender_name, amount_minor, unallocated_amount_minor, currency_code,
			ledger_transaction_id, status, received_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING `+depositCols,
		d.UserID, d.SalaryAccountID, d.ProviderName, d.ProviderReference,
		d.SenderName, d.AmountMinor, d.UnallocatedAmountMinor, d.CurrencyCode,
		d.LedgerTransactionID, d.Status, d.ReceivedAt,
	))
}

func (r *SplitRepository) GetDepositByProviderRef(ctx context.Context, db DBTX, ref string) (domain.SalaryDeposit, error) {
	if db == nil {
		db = r.db
	}
	return scanDeposit(db.QueryRow(ctx, "SELECT "+depositCols+" FROM salary_deposits WHERE provider_reference = $1", ref))
}

func (r *SplitRepository) LockDepositForUpdate(ctx context.Context, db DBTX, depositID uuid.UUID) (domain.SalaryDeposit, error) {
	return scanDeposit(db.QueryRow(ctx, "SELECT "+depositCols+" FROM salary_deposits WHERE id = $1 FOR UPDATE", depositID))
}

func (r *SplitRepository) GetOldestUnallocatedDeposit(ctx context.Context, db DBTX, userID uuid.UUID) (domain.SalaryDeposit, error) {
	if db == nil {
		db = r.db
	}
	return scanDeposit(db.QueryRow(ctx, `
		SELECT `+depositCols+`
		FROM salary_deposits
		WHERE user_id = $1 AND unallocated_amount_minor > 0
		ORDER BY received_at ASC
		LIMIT 1
	`, userID))
}

func (r *SplitRepository) GetLatestDeposit(ctx context.Context, db DBTX, userID uuid.UUID) (domain.SalaryDeposit, error) {
	if db == nil {
		db = r.db
	}
	return scanDeposit(db.QueryRow(ctx, `
		SELECT `+depositCols+` FROM salary_deposits WHERE user_id = $1 ORDER BY received_at DESC LIMIT 1
	`, userID))
}

func (r *SplitRepository) SumUnallocatedForUser(ctx context.Context, db DBTX, userID uuid.UUID) (money.MinorUnits, error) {
	if db == nil {
		db = r.db
	}
	var sum int64
	err := db.QueryRow(ctx, `
		SELECT COALESCE(SUM(unallocated_amount_minor), 0)
		FROM salary_deposits
		WHERE user_id = $1 AND unallocated_amount_minor > 0
	`, userID).Scan(&sum)
	return money.MinorUnits(sum), err
}

func (r *SplitRepository) UpdateDepositUnallocated(ctx context.Context, db DBTX, depositID uuid.UUID, unallocated money.MinorUnits, status domain.SalaryDepositStatus) error {
	_, err := db.Exec(ctx, `
		UPDATE salary_deposits
		SET unallocated_amount_minor = $2, status = $3, updated_at = NOW()
		WHERE id = $1
	`, depositID, unallocated, status)
	return err
}

func (r *SplitRepository) ListDepositsByUser(ctx context.Context, userID uuid.UUID, limit int) ([]domain.SalaryDeposit, error) {
	rows, err := r.db.Query(ctx, `
		SELECT `+depositCols+` FROM salary_deposits WHERE user_id = $1 ORDER BY received_at DESC LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.SalaryDeposit, 0)
	for rows.Next() {
		d, err := scanDeposit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

const execCols = `
	id, user_id, salary_deposit_id, trigger_type, idempotency_key,
	base_salary_minor, available_before_minor, total_allocated_minor, remainder_minor,
	currency_code, status, failure_reason, started_at, completed_at, created_at, updated_at
`

func scanExecution(row pgx.Row) (domain.SplitExecution, error) {
	var e domain.SplitExecution
	err := row.Scan(
		&e.ID, &e.UserID, &e.SalaryDepositID, &e.TriggerType, &e.IdempotencyKey,
		&e.BaseSalaryMinor, &e.AvailableBeforeMinor, &e.TotalAllocatedMinor, &e.RemainderMinor,
		&e.CurrencyCode, &e.Status, &e.FailureReason, &e.StartedAt, &e.CompletedAt, &e.CreatedAt, &e.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SplitExecution{}, ErrNotFound
	}
	return e, err
}

func (r *SplitRepository) GetExecutionByIdempotencyKey(ctx context.Context, db DBTX, key string) (domain.SplitExecution, error) {
	if db == nil {
		db = r.db
	}
	return scanExecution(db.QueryRow(ctx, "SELECT "+execCols+" FROM split_executions WHERE idempotency_key = $1", key))
}

func (r *SplitRepository) GetExecutionByID(ctx context.Context, db DBTX, id uuid.UUID) (domain.SplitExecution, error) {
	if db == nil {
		db = r.db
	}
	return scanExecution(db.QueryRow(ctx, "SELECT "+execCols+" FROM split_executions WHERE id = $1", id))
}

func (r *SplitRepository) CreateExecution(ctx context.Context, db DBTX, e domain.SplitExecution) (domain.SplitExecution, error) {
	return scanExecution(db.QueryRow(ctx, `
		INSERT INTO split_executions (
			user_id, salary_deposit_id, trigger_type, idempotency_key,
			base_salary_minor, available_before_minor, total_allocated_minor, remainder_minor,
			currency_code, status, failure_reason, started_at, completed_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		RETURNING `+execCols,
		e.UserID, e.SalaryDepositID, e.TriggerType, e.IdempotencyKey,
		e.BaseSalaryMinor, e.AvailableBeforeMinor, e.TotalAllocatedMinor, e.RemainderMinor,
		e.CurrencyCode, e.Status, e.FailureReason, e.StartedAt, e.CompletedAt,
	))
}

func (r *SplitRepository) UpdateExecutionStatus(ctx context.Context, db DBTX, id uuid.UUID, totalAllocated, remainder money.MinorUnits, status domain.SplitExecutionStatus, failureReason *string, completedAt *time.Time) error {
	if db == nil {
		db = r.db
	}
	_, err := db.Exec(ctx, `
		UPDATE split_executions
		SET total_allocated_minor = $2,
		    remainder_minor = $3,
		    status = $4,
		    failure_reason = $5,
		    completed_at = COALESCE($6, completed_at),
		    updated_at = NOW()
		WHERE id = $1
	`, id, totalAllocated, remainder, status, failureReason, completedAt)
	return err
}

func (r *SplitRepository) ListExecutionsByUser(ctx context.Context, userID uuid.UUID, status string, page, size int) ([]domain.SplitExecution, int64, error) {
	where := []string{"user_id = $1"}
	args := []any{userID}
	idx := 2
	if st := strings.ToUpper(strings.TrimSpace(status)); st != "" && st != "ALL" {
		where = append(where, fmt.Sprintf("status = $%d", idx))
		args = append(args, st)
		idx++
	}
	whereClause := strings.Join(where, " AND ")
	var total int64
	if err := r.db.QueryRow(ctx, "SELECT COUNT(*) FROM split_executions WHERE "+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, size, page*size)
	rows, err := r.db.Query(ctx, fmt.Sprintf(`
		SELECT %s FROM split_executions
		WHERE %s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, execCols, whereClause, idx, idx+1), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]domain.SplitExecution, 0)
	for rows.Next() {
		e, err := scanExecution(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

func (r *SplitRepository) ListStuckExecutions(ctx context.Context, updatedBefore time.Time, limit int) ([]domain.SplitExecution, error) {
	rows, err := r.db.Query(ctx, `
		SELECT `+execCols+`
		FROM split_executions
		WHERE status IN ('PENDING', 'IN_PROGRESS') AND updated_at < $1
		ORDER BY updated_at ASC
		LIMIT $2
	`, updatedBefore, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.SplitExecution, 0)
	for rows.Next() {
		e, err := scanExecution(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

const itemCols = `
	id, execution_id, split_rule_id, rule_name_snapshot, destination_type, destination_id,
	destination_name_snapshot, destination_subtitle_snapshot, allocation_type_snapshot,
	allocation_value_snapshot, priority_snapshot, requested_amount_minor, allocated_amount_minor,
	available_at_evaluation_minor, currency_code, status, skip_or_failure_reason,
	ledger_transaction_id, settlement_ledger_transaction_id, created_at, updated_at
`

func scanExecutionItem(row pgx.Row) (domain.SplitExecutionItem, error) {
	var it domain.SplitExecutionItem
	err := row.Scan(
		&it.ID, &it.ExecutionID, &it.SplitRuleID, &it.RuleNameSnapshot, &it.DestinationType, &it.DestinationID,
		&it.DestinationNameSnapshot, &it.DestinationSubtitleSnapshot, &it.AllocationTypeSnapshot,
		&it.AllocationValueSnapshot, &it.PrioritySnapshot, &it.RequestedAmountMinor, &it.AllocatedAmountMinor,
		&it.AvailableAtEvaluationMinor, &it.CurrencyCode, &it.Status, &it.SkipOrFailureReason,
		&it.LedgerTransactionID, &it.SettlementLedgerTransactionID, &it.CreatedAt, &it.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SplitExecutionItem{}, ErrNotFound
	}
	return it, err
}

func (r *SplitRepository) CreateExecutionItem(ctx context.Context, db DBTX, it domain.SplitExecutionItem) (domain.SplitExecutionItem, error) {
	return scanExecutionItem(db.QueryRow(ctx, `
		INSERT INTO split_execution_items (
			execution_id, split_rule_id, rule_name_snapshot, destination_type, destination_id,
			destination_name_snapshot, destination_subtitle_snapshot, allocation_type_snapshot,
			allocation_value_snapshot, priority_snapshot, requested_amount_minor, allocated_amount_minor,
			available_at_evaluation_minor, currency_code, status, skip_or_failure_reason, ledger_transaction_id
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
		RETURNING `+itemCols,
		it.ExecutionID, it.SplitRuleID, it.RuleNameSnapshot, it.DestinationType, it.DestinationID,
		it.DestinationNameSnapshot, it.DestinationSubtitleSnapshot, it.AllocationTypeSnapshot,
		it.AllocationValueSnapshot, it.PrioritySnapshot, it.RequestedAmountMinor, it.AllocatedAmountMinor,
		it.AvailableAtEvaluationMinor, it.CurrencyCode, it.Status, it.SkipOrFailureReason, it.LedgerTransactionID,
	))
}

func (r *SplitRepository) ListItemsByExecutionID(ctx context.Context, db DBTX, executionID uuid.UUID) ([]domain.SplitExecutionItem, error) {
	if db == nil {
		db = r.db
	}
	rows, err := db.Query(ctx, `
		SELECT `+itemCols+`
		FROM split_execution_items
		WHERE execution_id = $1
		ORDER BY priority_snapshot ASC, created_at ASC
	`, executionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.SplitExecutionItem, 0)
	for rows.Next() {
		it, err := scanExecutionItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (r *SplitRepository) UpdateExecutionItemOutcome(ctx context.Context, db DBTX, itemID uuid.UUID, status domain.SplitItemStatus, allocatedMinor money.MinorUnits, settlementTxID *uuid.UUID, reason *string) error {
	_, err := db.Exec(ctx, `
		UPDATE split_execution_items
		SET status = $2,
		    allocated_amount_minor = $3,
		    settlement_ledger_transaction_id = COALESCE($4, settlement_ledger_transaction_id),
		    skip_or_failure_reason = COALESCE($5, skip_or_failure_reason),
		    updated_at = NOW()
		WHERE id = $1
	`, itemID, status, allocatedMinor, settlementTxID, reason)
	return err
}

func (r *SplitRepository) CountItemsByExecutionIDs(ctx context.Context, executionIDs []uuid.UUID) (map[uuid.UUID]int, error) {
	out := make(map[uuid.UUID]int, len(executionIDs))
	if len(executionIDs) == 0 {
		return out, nil
	}
	rows, err := r.db.Query(ctx, `
		SELECT execution_id, COUNT(*) FROM split_execution_items WHERE execution_id = ANY($1) GROUP BY execution_id
	`, executionIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var cnt int
		if err := rows.Scan(&id, &cnt); err != nil {
			return nil, err
		}
		out[id] = cnt
	}
	return out, rows.Err()
}

const transferCols = `
	id, user_id, execution_id, execution_item_id, beneficiary_id, idempotency_key,
	provider_name, provider_reference, bank_code, bank_name, account_number_snapshot,
	account_name_snapshot, narration, amount_minor, currency_code, status, attempt_count,
	gateway_message, hold_ledger_transaction_id, final_ledger_transaction_id,
	last_checked_at, settled_at, created_at, updated_at
`

func scanExternalTransfer(row pgx.Row) (domain.ExternalTransfer, error) {
	var t domain.ExternalTransfer
	err := row.Scan(
		&t.ID, &t.UserID, &t.ExecutionID, &t.ExecutionItemID, &t.BeneficiaryID, &t.IdempotencyKey,
		&t.ProviderName, &t.ProviderReference, &t.BankCode, &t.BankName, &t.AccountNumberSnapshot,
		&t.AccountNameSnapshot, &t.Narration, &t.AmountMinor, &t.CurrencyCode, &t.Status, &t.AttemptCount,
		&t.GatewayMessage, &t.HoldLedgerTransactionID, &t.FinalLedgerTransactionID,
		&t.LastCheckedAt, &t.SettledAt, &t.CreatedAt, &t.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ExternalTransfer{}, ErrNotFound
	}
	return t, err
}

func (r *SplitRepository) CreateExternalTransfer(ctx context.Context, db DBTX, t domain.ExternalTransfer) (domain.ExternalTransfer, error) {
	return scanExternalTransfer(db.QueryRow(ctx, `
		INSERT INTO external_transfers (
			user_id, execution_id, execution_item_id, beneficiary_id, idempotency_key,
			provider_name, bank_code, bank_name, account_number_snapshot, account_name_snapshot,
			narration, amount_minor, currency_code, status, hold_ledger_transaction_id
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
		RETURNING `+transferCols,
		t.UserID, t.ExecutionID, t.ExecutionItemID, t.BeneficiaryID, t.IdempotencyKey,
		t.ProviderName, t.BankCode, t.BankName, t.AccountNumberSnapshot, t.AccountNameSnapshot,
		t.Narration, t.AmountMinor, t.CurrencyCode, t.Status, t.HoldLedgerTransactionID,
	))
}

func (r *SplitRepository) ListTransfersByExecutionID(ctx context.Context, db DBTX, executionID uuid.UUID) ([]domain.ExternalTransfer, error) {
	if db == nil {
		db = r.db
	}
	rows, err := db.Query(ctx, `
		SELECT `+transferCols+` FROM external_transfers WHERE execution_id = $1 ORDER BY created_at ASC
	`, executionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.ExternalTransfer, 0)
	for rows.Next() {
		t, err := scanExternalTransfer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *SplitRepository) LockTransferByIDForUpdate(ctx context.Context, db DBTX, transferID uuid.UUID) (domain.ExternalTransfer, error) {
	return scanExternalTransfer(db.QueryRow(ctx, "SELECT "+transferCols+" FROM external_transfers WHERE id = $1 FOR UPDATE", transferID))
}

func (r *SplitRepository) LockTransferByReferenceForUpdate(ctx context.Context, db DBTX, ref string) (domain.ExternalTransfer, error) {
	return scanExternalTransfer(db.QueryRow(ctx, `
		SELECT `+transferCols+`
		FROM external_transfers
		WHERE idempotency_key = $1 OR provider_reference = $1
		ORDER BY created_at DESC
		LIMIT 1
		FOR UPDATE
	`, ref))
}

func (r *SplitRepository) UpdateTransferDispatchState(ctx context.Context, db DBTX, transferID uuid.UUID, status domain.TransferStatus, providerRef, gatewayMsg *string, incrementAttempt bool) error {
	if db == nil {
		db = r.db
	}
	attemptDelta := 0
	if incrementAttempt {
		attemptDelta = 1
	}
	_, err := db.Exec(ctx, `
		UPDATE external_transfers
		SET status = $2,
		    provider_reference = COALESCE($3, provider_reference),
		    gateway_message = COALESCE($4, gateway_message),
		    attempt_count = attempt_count + $5,
		    last_checked_at = NOW(),
		    updated_at = NOW()
		WHERE id = $1
	`, transferID, status, providerRef, gatewayMsg, attemptDelta)
	return err
}

func (r *SplitRepository) MarkTransferFinalized(ctx context.Context, db DBTX, transferID uuid.UUID, status domain.TransferStatus, finalTxID uuid.UUID, providerRef, msg *string) error {
	_, err := db.Exec(ctx, `
		UPDATE external_transfers
		SET status = $2::varchar,
		    final_ledger_transaction_id = $3,
		    provider_reference = COALESCE($4, provider_reference),
		    gateway_message = COALESCE($5, gateway_message),
		    settled_at = CASE WHEN $2::varchar = 'SUCCESS' THEN COALESCE(settled_at, NOW()) ELSE settled_at END,
		    last_checked_at = NOW(),
		    updated_at = NOW()
		WHERE id = $1
	`, transferID, status, finalTxID, providerRef, msg)
	return err
}

func (r *SplitRepository) ListStalePendingTransfers(ctx context.Context, updatedBefore time.Time, limit int) ([]domain.ExternalTransfer, error) {
	rows, err := r.db.Query(ctx, `
		SELECT `+transferCols+`
		FROM external_transfers
		WHERE status IN ('INITIATED', 'PENDING', 'RETRYING') AND updated_at < $1
		ORDER BY updated_at ASC
		LIMIT $2
	`, updatedBefore, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.ExternalTransfer, 0)
	for rows.Next() {
		t, err := scanExternalTransfer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *SplitRepository) InsertWebhookEvent(ctx context.Context, db DBTX, ev domain.WebhookEvent) (domain.WebhookEvent, error) {
	if db == nil {
		db = r.db
	}
	err := db.QueryRow(ctx, `
		INSERT INTO webhook_events (provider, provider_event_id, event_type, payload_hash, raw_payload, status)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, received_at
	`, ev.Provider, ev.ProviderEventID, ev.EventType, ev.PayloadHash, ev.RawPayload, ev.Status).
		Scan(&ev.ID, &ev.ReceivedAt)
	if err != nil && isUniqueViolation(err) {
		return domain.WebhookEvent{}, ErrDuplicateWebhook
	}
	return ev, err
}

func (r *SplitRepository) UpdateWebhookEventStatus(ctx context.Context, db DBTX, id uuid.UUID, status domain.WebhookStatus, errMsg *string) error {
	if db == nil {
		db = r.db
	}
	_, err := db.Exec(ctx, `
		UPDATE webhook_events
		SET status = $2, error_message = $3, processed_at = NOW()
		WHERE id = $1
	`, id, status, errMsg)
	return err
}

type MonthlySummaryTarget struct {
	UserID         uuid.UUID
	Email          string
	FirstName      string
	CurrencyCode   string
	ExecutionCount int64
	TotalAllocated money.MinorUnits
}

func (r *SplitRepository) ListMonthlySummaryTargets(ctx context.Context, startUTC, endUTC time.Time) ([]MonthlySummaryTarget, error) {
	rows, err := r.db.Query(ctx, `
		SELECT u.id, u.email, u.first_name, u.currency_code,
		       COUNT(se.id) AS exec_count, COALESCE(SUM(se.total_allocated_minor), 0) AS total_alloc
		FROM users u
		JOIN split_executions se ON se.user_id = u.id
		LEFT JOIN notification_preferences np ON np.user_id = u.id
		WHERE u.active = TRUE
		  AND se.created_at >= $1 AND se.created_at < $2
		  AND se.status IN ('COMPLETED', 'PARTIALLY_COMPLETED')
		  AND COALESCE(np.email_monthly_summary, TRUE) = TRUE
		GROUP BY u.id, u.email, u.first_name, u.currency_code
	`, startUTC, endUTC)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MonthlySummaryTarget, 0)
	for rows.Next() {
		var t MonthlySummaryTarget
		var total int64
		if err := rows.Scan(&t.UserID, &t.Email, &t.FirstName, &t.CurrencyCode, &t.ExecutionCount, &total); err != nil {
			return nil, err
		}
		t.TotalAllocated = money.MinorUnits(total)
		out = append(out, t)
	}
	return out, rows.Err()
}
