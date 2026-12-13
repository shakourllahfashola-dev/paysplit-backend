package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/db"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/security"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/repository/postgres"
)

type SplitEngine struct {
	txMgr      *db.TxManager
	splitRepo  *postgres.SplitRepository
	destRepo   *postgres.DestinationRepository
	ledgerRepo *postgres.LedgerRepository
	salaryRepo *postgres.SalaryAccountRepository
	ledgerSvc  *LedgerService
	payment    domain.PaymentGateway
	notif      *NotificationService
	audit      *AuditService
	logger     *slog.Logger
}

func NewSplitEngine(
	txMgr *db.TxManager,
	splitRepo *postgres.SplitRepository,
	destRepo *postgres.DestinationRepository,
	ledgerRepo *postgres.LedgerRepository,
	salaryRepo *postgres.SalaryAccountRepository,
	ledgerSvc *LedgerService,
	payment domain.PaymentGateway,
	notif *NotificationService,
	audit *AuditService,
	logger *slog.Logger,
) *SplitEngine {
	if logger == nil {
		logger = slog.Default()
	}
	return &SplitEngine{
		txMgr:      txMgr,
		splitRepo:  splitRepo,
		destRepo:   destRepo,
		ledgerRepo: ledgerRepo,
		salaryRepo: salaryRepo,
		ledgerSvc:  ledgerSvc,
		payment:    payment,
		notif:      notif,
		audit:      audit,
		logger:     logger,
	}
}

type RunNowPreviewItem struct {
	SplitRuleID        uuid.UUID              `json:"splitRuleId"`
	RuleName           string                 `json:"ruleName"`
	DestinationType    domain.DestinationType `json:"destinationType"`
	DestinationID      uuid.UUID              `json:"destinationId"`
	DestinationName    string                 `json:"destinationName"`
	AllocationType     domain.AllocationType  `json:"allocationType"`
	Priority           int16                  `json:"priority"`
	RequestedMinor     money.MinorUnits       `json:"requestedAmountMinor"`
	ProjectedMinor     money.MinorUnits       `json:"projectedAmountMinor"`
	WillSkip           bool                   `json:"willSkip"`
	SkipReason         *string                `json:"skipReason,omitempty"`
}

type RunNowPreviewResponse struct {
	TargetSalaryDepositID          *uuid.UUID          `json:"targetSalaryDepositId"`
	BaseSalaryMinor                money.MinorUnits    `json:"baseSalaryMinor"`
	SplittableAvailableMinor       money.MinorUnits    `json:"splittableAvailableMinor"`
	TotalSalaryBalanceMinor        money.MinorUnits    `json:"totalSalaryBalanceMinor"`
	ReturnedWalletFundsExcluded    money.MinorUnits    `json:"returnedWalletFundsExcludedMinor"`
	ProjectedAllocatedMinor        money.MinorUnits    `json:"projectedAllocatedMinor"`
	ProjectedRemainderMinor        money.MinorUnits    `json:"projectedRemainderMinor"`
	CurrencyCode                   string              `json:"currencyCode"`
	CanRunNow                      bool                `json:"canRunNow"`
	BlockedReason                  *string             `json:"blockedReason,omitempty"`
	Items                          []RunNowPreviewItem `json:"items"`
}

type SplitExecutionItemView struct {
	ID                         uuid.UUID              `json:"id"`
	SplitRuleID                *uuid.UUID             `json:"splitRuleId"`
	RuleName                   string                 `json:"ruleName"`
	DestinationType            domain.DestinationType `json:"destinationType"`
	DestinationID              uuid.UUID              `json:"destinationId"`
	DestinationName            string                 `json:"destinationName"`
	DestinationSubtitle        string                 `json:"destinationSubtitle"`
	AllocationType             domain.AllocationType  `json:"allocationType"`
	AllocationValue            int64                  `json:"allocationValue"`
	Priority                   int16                  `json:"priority"`
	RequestedAmountMinor       money.MinorUnits       `json:"requestedAmountMinor"`
	AllocatedAmountMinor       money.MinorUnits       `json:"allocatedAmountMinor"`
	AvailableAtEvaluationMinor money.MinorUnits       `json:"availableAtEvaluationMinor"`
	Status                     domain.SplitItemStatus `json:"status"`
	SkipOrFailureReason        *string                `json:"skipOrFailureReason"`
	TransferStatus             *domain.TransferStatus `json:"transferStatus,omitempty"`
	TransferProviderReference  *string                `json:"transferProviderReference,omitempty"`
}

type SplitExecutionSummaryView struct {
	ID                   uuid.UUID                   `json:"id"`
	SalaryDepositID      uuid.UUID                   `json:"salaryDepositId"`
	TriggerType          domain.SplitTriggerType     `json:"triggerType"`
	BaseSalaryMinor      money.MinorUnits            `json:"baseSalaryMinor"`
	AvailableBeforeMinor money.MinorUnits            `json:"availableBeforeMinor"`
	TotalAllocatedMinor  money.MinorUnits            `json:"totalAllocatedMinor"`
	RemainderMinor       money.MinorUnits            `json:"remainderMinor"`
	CurrencyCode         string                      `json:"currencyCode"`
	Status               domain.SplitExecutionStatus `json:"status"`
	ItemCount            int                         `json:"itemCount"`
	StartedAt            time.Time                   `json:"startedAt"`
	CompletedAt          *time.Time                  `json:"completedAt"`
}

type SplitExecutionDetailResponse struct {
	SplitExecutionSummaryView
	FailureReason *string                  `json:"failureReason"`
	Items         []SplitExecutionItemView `json:"items"`
}

type SplitHistoryPageResponse struct {
	Items      []SplitExecutionSummaryView `json:"items"`
	Page       int                         `json:"page"`
	Size       int                         `json:"size"`
	TotalItems int64                       `json:"totalItems"`
	TotalPages int                         `json:"totalPages"`
}

// RecordIncomingSalaryInTx records a confirmed salary deposit and posts DEBIT PROVIDER_SETTLEMENT / CREDIT USER_SALARY.
func (s *SplitEngine) RecordIncomingSalaryInTx(
	ctx context.Context,
	tx pgx.Tx,
	salAcct domain.SalaryAccount,
	providerRef string,
	senderName string,
	amountMinor money.MinorUnits,
	receivedAt time.Time,
) (domain.SalaryDeposit, bool, error) {
	if existing, err := s.splitRepo.GetDepositByProviderRef(ctx, tx, providerRef); err == nil {
		return existing, false, nil
	} else if !errors.Is(err, postgres.ErrNotFound) {
		return domain.SalaryDeposit{}, false, problem.Internal(err)
	}

	provSettlement, err := s.ledgerRepo.EnsureSystemAccount(ctx, tx, domain.LedgerProviderSettlement, salAcct.CurrencyCode)
	if err != nil {
		return domain.SalaryDeposit{}, false, problem.Internal(err)
	}
	userSalary, err := s.ledgerRepo.EnsureUserAccount(ctx, tx, salAcct.UserID, domain.LedgerUserSalary, salAcct.CurrencyCode)
	if err != nil {
		return domain.SalaryDeposit{}, false, problem.Internal(err)
	}

	if strings.TrimSpace(senderName) == "" {
		senderName = "Payroll Employer"
	}

	lt, err := s.ledgerSvc.PostBalancedInTx(ctx, tx, PostTransactionRequest{
		IdempotencyKey:  "salary-deposit:" + salAcct.ProviderName + ":" + providerRef,
		TransactionType: domain.TxSalaryDeposit,
		Description:     "Salary deposit from " + senderName,
		CurrencyCode:    salAcct.CurrencyCode,
		Metadata: map[string]any{
			"senderName":        senderName,
			"providerReference": providerRef,
			"salaryAccountId":   salAcct.ID.String(),
		},
		Postings: []LedgerPosting{
			{AccountID: provSettlement.ID, Direction: domain.DirectionDebit, Amount: amountMinor},
			{AccountID: userSalary.ID, Direction: domain.DirectionCredit, Amount: amountMinor},
		},
	})
	if err != nil {
		return domain.SalaryDeposit{}, false, err
	}

	dep, err := s.splitRepo.CreateDeposit(ctx, tx, domain.SalaryDeposit{
		UserID:                 salAcct.UserID,
		SalaryAccountID:        salAcct.ID,
		ProviderName:           salAcct.ProviderName,
		ProviderReference:      providerRef,
		SenderName:             senderName,
		AmountMinor:            amountMinor,
		UnallocatedAmountMinor: amountMinor,
		CurrencyCode:           salAcct.CurrencyCode,
		LedgerTransactionID:    lt.ID,
		Status:                 domain.DepositConfirmed,
		ReceivedAt:             receivedAt,
	})
	if err != nil {
		return domain.SalaryDeposit{}, false, problem.Internal(err)
	}
	return dep, true, nil
}

func (s *SplitEngine) RunNowPreview(ctx context.Context, userID uuid.UUID) (RunNowPreviewResponse, error) {
	salAcct, err := s.ledgerRepo.EnsureUserAccount(ctx, nil, userID, domain.LedgerUserSalary, money.DefaultCurrency)
	if err != nil {
		return RunNowPreviewResponse{}, problem.Internal(err)
	}
	totalSalBal, err := s.ledgerRepo.GetAccountBalance(ctx, nil, salAcct.ID)
	if err != nil {
		return RunNowPreviewResponse{}, problem.Internal(err)
	}
	totalUnallocated, err := s.splitRepo.SumUnallocatedForUser(ctx, nil, userID)
	if err != nil {
		return RunNowPreviewResponse{}, problem.Internal(err)
	}
	excluded := totalSalBal - totalUnallocated
	if excluded < 0 {
		excluded = 0
	}

	dep, depErr := s.splitRepo.GetOldestUnallocatedDeposit(ctx, nil, userID)
	rules, err := s.splitRepo.ListRulesByUser(ctx, nil, userID, "ACTIVE", "")
	if err != nil {
		return RunNowPreviewResponse{}, problem.Internal(err)
	}

	if depErr != nil {
		reason := "No unallocated salary deposit available to split."
		return RunNowPreviewResponse{
			TotalSalaryBalanceMinor:     totalSalBal,
			SplittableAvailableMinor:    0,
			ReturnedWalletFundsExcluded: excluded,
			CurrencyCode:                money.DefaultCurrency,
			CanRunNow:                   false,
			BlockedReason:               &reason,
			Items:                       []RunNowPreviewItem{},
		}, nil
	}

	splittable := dep.UnallocatedAmountMinor
	if totalSalBal < splittable {
		splittable = totalSalBal
	}

	if len(rules) == 0 {
		reason := "No active split rules configured."
		return RunNowPreviewResponse{
			TargetSalaryDepositID:       &dep.ID,
			BaseSalaryMinor:             dep.AmountMinor,
			SplittableAvailableMinor:    splittable,
			TotalSalaryBalanceMinor:     totalSalBal,
			ReturnedWalletFundsExcluded: excluded,
			ProjectedRemainderMinor:     splittable,
			CurrencyCode:                dep.CurrencyCode,
			CanRunNow:                   false,
			BlockedReason:               &reason,
			Items:                       []RunNowPreviewItem{},
		}, nil
	}

	wallets, _ := s.destRepo.ListActiveWalletsByUser(ctx, nil, userID)
	bens, _ := s.destRepo.ListBeneficiariesByUser(ctx, nil, userID)
	wMap := make(map[uuid.UUID]domain.Wallet, len(wallets))
	for _, w := range wallets {
		wMap[w.ID] = w
	}
	bMap := make(map[uuid.UUID]domain.Beneficiary, len(bens))
	for _, b := range bens {
		bMap[b.ID] = b
	}

	remaining := splittable
	var totalProj money.MinorUnits
	items := make([]RunNowPreviewItem, 0, len(rules))
	for _, r := range rules {
		destName, _ := resolveDestinationMeta(r.DestinationType, r.DestinationID, wMap, bMap)
		reqAmt := computeRequestedAmount(dep.AmountMinor, r)
		item := RunNowPreviewItem{
			SplitRuleID:     r.ID,
			RuleName:        r.Name,
			DestinationType: r.DestinationType,
			DestinationID:   r.DestinationID,
			DestinationName: destName,
			AllocationType:  r.AllocationType,
			Priority:        r.Priority,
			RequestedMinor:  reqAmt,
		}
		if reqAmt > remaining {
			reason := fmt.Sprintf("Insufficient remaining funds (%s available)", money.FormatNGN(remaining))
			item.WillSkip = true
			item.SkipReason = &reason
		} else if reqAmt > 0 {
			item.ProjectedMinor = reqAmt
			remaining -= reqAmt
			totalProj += reqAmt
		}
		items = append(items, item)
	}

	canRun := splittable > 0 && len(rules) > 0 && totalProj > 0
	var blockedReason *string
	if !canRun {
		reason := "Available unallocated salary balance cannot fund any active split rule."
		blockedReason = &reason
	}

	return RunNowPreviewResponse{
		TargetSalaryDepositID:       &dep.ID,
		BaseSalaryMinor:             dep.AmountMinor,
		SplittableAvailableMinor:    splittable,
		TotalSalaryBalanceMinor:     totalSalBal,
		ReturnedWalletFundsExcluded: excluded,
		ProjectedAllocatedMinor:     totalProj,
		ProjectedRemainderMinor:     remaining,
		CurrencyCode:                dep.CurrencyCode,
		CanRunNow:                   canRun,
		BlockedReason:               blockedReason,
		Items:                       items,
	}, nil
}

// ExecuteManualRunNow runs Phase A (ACID DB commit) and Phase B (outside DB tx) for an eligible salary deposit.
func (s *SplitEngine) ExecuteManualRunNow(ctx context.Context, userID uuid.UUID, idempotencyKey string, salaryDepositID *uuid.UUID) (SplitExecutionDetailResponse, error) {
	idemKey := strings.TrimSpace(idempotencyKey)
	if idemKey == "" || len(idemKey) > 128 {
		return SplitExecutionDetailResponse{}, problem.BadRequest("IDEMPOTENCY_KEY_REQUIRED", "Idempotency-Key header is required.")
	}
	scopedKey := "manual-run:" + userID.String() + ":" + idemKey

	if existing, err := s.splitRepo.GetExecutionByIdempotencyKey(ctx, nil, scopedKey); err == nil {
		return s.GetExecutionDetail(ctx, userID, existing.ID)
	}

	var targetDepID uuid.UUID
	if salaryDepositID != nil {
		targetDepID = *salaryDepositID
	} else {
		dep, err := s.splitRepo.GetOldestUnallocatedDeposit(ctx, nil, userID)
		if err != nil {
			return SplitExecutionDetailResponse{}, problem.Unprocessable("NO_UNALLOCATED_SALARY", "No unallocated salary deposit is available to split.")
		}
		targetDepID = dep.ID
	}

	exec, pendingTransfers, alreadyExisted, err := s.runPhaseA(ctx, userID, targetDepID, domain.TriggerManualRunNow, scopedKey)
	if err != nil {
		return SplitExecutionDetailResponse{}, err
	}
	if !alreadyExisted && len(pendingTransfers) > 0 {
		s.dispatchTransfersPhaseB(ctx, exec, pendingTransfers)
	} else if !alreadyExisted {
		s.notif.NotifySplitSummary(ctx, exec)
	}

	return s.GetExecutionDetail(ctx, userID, exec.ID)
}

// ExecuteAutomaticSplitForDeposit commits Phase A and dispatches Phase B outside any DB transaction.
func (s *SplitEngine) ExecuteAutomaticSplitForDeposit(ctx context.Context, userID, depositID uuid.UUID) (domain.SplitExecution, error) {
	scopedKey := "auto-split:deposit:" + depositID.String()
	exec, pendingTransfers, alreadyExisted, err := s.runPhaseA(ctx, userID, depositID, domain.TriggerAutomaticPayIn, scopedKey)
	if err != nil {
		return domain.SplitExecution{}, err
	}
	if !alreadyExisted && len(pendingTransfers) > 0 {
		s.dispatchTransfersPhaseB(ctx, exec, pendingTransfers)
		if refreshed, rErr := s.splitRepo.GetExecutionByID(ctx, nil, exec.ID); rErr == nil {
			exec = refreshed
		}
	} else if !alreadyExisted {
		s.notif.NotifySplitSummary(ctx, exec)
	}
	return exec, nil
}

// ExecutePhaseAOnly runs only Phase A inside an existing or standalone transaction (for callers that must commit first before Phase B).
func (s *SplitEngine) ExecutePhaseAForDeposit(ctx context.Context, userID, depositID uuid.UUID) (domain.SplitExecution, []domain.ExternalTransfer, bool, error) {
	scopedKey := "auto-split:deposit:" + depositID.String()
	return s.runPhaseA(ctx, userID, depositID, domain.TriggerAutomaticPayIn, scopedKey)
}

// DispatchPhaseBOutsideTx dispatches Phase B transfers strictly outside any DB transaction.
func (s *SplitEngine) DispatchPhaseBOutsideTx(ctx context.Context, exec domain.SplitExecution, transfers []domain.ExternalTransfer) {
	if len(transfers) > 0 {
		s.dispatchTransfersPhaseB(ctx, exec, transfers)
		return
	}
	s.notif.NotifySplitSummary(ctx, exec)
}

func (s *SplitEngine) runPhaseA(
	ctx context.Context,
	userID, depositID uuid.UUID,
	trigger domain.SplitTriggerType,
	idempotencyKey string,
) (domain.SplitExecution, []domain.ExternalTransfer, bool, error) {
	var exec domain.SplitExecution
	var transfers []domain.ExternalTransfer
	var alreadyExisted bool

	err := s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if existing, err := s.splitRepo.GetExecutionByIdempotencyKey(ctx, tx, idempotencyKey); err == nil {
			exec = existing
			alreadyExisted = true
			return nil
		}

		dep, err := s.splitRepo.LockDepositForUpdate(ctx, tx, depositID)
		if err != nil || dep.UserID != userID {
			return problem.NotFound("SALARY_DEPOSIT_NOT_FOUND", "Salary deposit not found.")
		}
		if dep.UnallocatedAmountMinor <= 0 {
			return problem.Unprocessable("NO_UNALLOCATED_SALARY", "No unallocated salary balance remains for this deposit.")
		}

		rules, err := s.splitRepo.ListRulesByUser(ctx, tx, userID, "ACTIVE", "")
		if err != nil {
			return problem.Internal(err)
		}
		if len(rules) == 0 {
			return problem.Unprocessable("NO_ACTIVE_SPLIT_RULES", "Create and activate at least one split rule before running a split.")
		}

		salLedgerAcc, err := s.ledgerRepo.EnsureUserAccount(ctx, tx, userID, domain.LedgerUserSalary, dep.CurrencyCode)
		if err != nil {
			return problem.Internal(err)
		}
		pendingPayoutAcc, err := s.ledgerRepo.EnsureUserAccount(ctx, tx, userID, domain.LedgerUserPendingPayout, dep.CurrencyCode)
		if err != nil {
			return problem.Internal(err)
		}

		wallets, err := s.destRepo.ListActiveWalletsByUser(ctx, tx, userID)
		if err != nil {
			return problem.Internal(err)
		}
		bens, err := s.destRepo.ListBeneficiariesByUser(ctx, tx, userID)
		if err != nil {
			return problem.Internal(err)
		}
		walletMap := make(map[uuid.UUID]domain.Wallet, len(wallets))
		lockIDs := []uuid.UUID{salLedgerAcc.ID, pendingPayoutAcc.ID}
		for _, w := range wallets {
			walletMap[w.ID] = w
			lockIDs = append(lockIDs, w.LedgerAccountID)
		}
		benMap := make(map[uuid.UUID]domain.Beneficiary, len(bens))
		for _, b := range bens {
			benMap[b.ID] = b
		}

		if _, err := s.ledgerRepo.LockAccountsForUpdate(ctx, tx, db.SortUUIDs(lockIDs)); err != nil {
			return problem.Internal(err)
		}

		salBalance, err := s.ledgerRepo.GetAccountBalance(ctx, tx, salLedgerAcc.ID)
		if err != nil {
			return problem.Internal(err)
		}
		available := dep.UnallocatedAmountMinor
		if salBalance < available {
			available = salBalance
		}
		if available <= 0 {
			return problem.Unprocessable("NO_UNALLOCATED_SALARY", "No available salary balance to split.")
		}

		now := time.Now().UTC()
		createdExec, err := s.splitRepo.CreateExecution(ctx, tx, domain.SplitExecution{
			UserID:               userID,
			SalaryDepositID:      dep.ID,
			TriggerType:          trigger,
			IdempotencyKey:       idempotencyKey,
			BaseSalaryMinor:      dep.AmountMinor,
			AvailableBeforeMinor: available,
			CurrencyCode:         dep.CurrencyCode,
			Status:               domain.ExecPending,
			StartedAt:            now,
		})
		if err != nil {
			return problem.Internal(err)
		}

		remaining := available
		var totalAllocated money.MinorUnits
		var succeededOrPendingCount, skippedOrFailedCount int

		for _, rule := range rules {
			requested := computeRequestedAmount(dep.AmountMinor, rule)
			var allocVal int64
			if rule.AllocationType == domain.AllocFixed && rule.FixedAmountMinor != nil {
				allocVal = int64(*rule.FixedAmountMinor)
			} else if rule.PercentageBPS != nil {
				allocVal = int64(*rule.PercentageBPS)
			}

			if rule.DestinationType == domain.DestWallet {
				w, ok := walletMap[rule.DestinationID]
				if !ok || w.Archived {
					reason := "Target wallet is archived or unavailable"
					_, _ = s.splitRepo.CreateExecutionItem(ctx, tx, domain.SplitExecutionItem{
						ExecutionID:                createdExec.ID,
						SplitRuleID:                &rule.ID,
						RuleNameSnapshot:           rule.Name,
						DestinationType:            rule.DestinationType,
						DestinationID:              rule.DestinationID,
						DestinationNameSnapshot:    "Archived Wallet",
						DestinationSubtitleSnapshot: "Internal Wallet",
						AllocationTypeSnapshot:     rule.AllocationType,
						AllocationValueSnapshot:    allocVal,
						PrioritySnapshot:           rule.Priority,
						RequestedAmountMinor:       requested,
						AllocatedAmountMinor:       0,
						AvailableAtEvaluationMinor: remaining,
						CurrencyCode:               dep.CurrencyCode,
						Status:                     domain.ItemFailed,
						SkipOrFailureReason:        &reason,
					})
					skippedOrFailedCount++
					continue
				}
				if requested > remaining {
					reason := fmt.Sprintf("Skipped — Insufficient Funds (requested %s, available %s)", money.FormatNGN(requested), money.FormatNGN(remaining))
					_, _ = s.splitRepo.CreateExecutionItem(ctx, tx, domain.SplitExecutionItem{
						ExecutionID:                createdExec.ID,
						SplitRuleID:                &rule.ID,
						RuleNameSnapshot:           rule.Name,
						DestinationType:            rule.DestinationType,
						DestinationID:              rule.DestinationID,
						DestinationNameSnapshot:    w.Name,
						DestinationSubtitleSnapshot: "Internal Wallet • " + string(w.Category),
						AllocationTypeSnapshot:     rule.AllocationType,
						AllocationValueSnapshot:    allocVal,
						PrioritySnapshot:           rule.Priority,
						RequestedAmountMinor:       requested,
						AllocatedAmountMinor:       0,
						AvailableAtEvaluationMinor: remaining,
						CurrencyCode:               dep.CurrencyCode,
						Status:                     domain.ItemSkippedInsufficientFunds,
						SkipOrFailureReason:        &reason,
					})
					skippedOrFailedCount++
					continue
				}

				lt, err := s.ledgerSvc.PostBalancedInTx(ctx, tx, PostTransactionRequest{
					IdempotencyKey:  fmt.Sprintf("split-alloc:%s:rule:%s", createdExec.ID.String(), rule.ID.String()),
					TransactionType: domain.TxSplitAllocation,
					Description:     fmt.Sprintf("Split allocation to %s (%s)", w.Name, rule.Name),
					CurrencyCode:    dep.CurrencyCode,
					Metadata: map[string]any{
						"executionId":     createdExec.ID.String(),
						"ruleId":          rule.ID.String(),
						"walletId":        w.ID.String(),
						"walletName":      w.Name,
						"destinationName": w.Name,
					},
					Postings: []LedgerPosting{
						{AccountID: salLedgerAcc.ID, Direction: domain.DirectionDebit, Amount: requested},
						{AccountID: w.LedgerAccountID, Direction: domain.DirectionCredit, Amount: requested},
					},
				})
				if err != nil {
					return err
				}

				_, err = s.splitRepo.CreateExecutionItem(ctx, tx, domain.SplitExecutionItem{
					ExecutionID:                createdExec.ID,
					SplitRuleID:                &rule.ID,
					RuleNameSnapshot:           rule.Name,
					DestinationType:            rule.DestinationType,
					DestinationID:              rule.DestinationID,
					DestinationNameSnapshot:    w.Name,
					DestinationSubtitleSnapshot: "Internal Wallet • " + string(w.Category),
					AllocationTypeSnapshot:     rule.AllocationType,
					AllocationValueSnapshot:    allocVal,
					PrioritySnapshot:           rule.Priority,
					RequestedAmountMinor:       requested,
					AllocatedAmountMinor:       requested,
					AvailableAtEvaluationMinor: remaining,
					CurrencyCode:               dep.CurrencyCode,
					Status:                     domain.ItemCompleted,
					LedgerTransactionID:        &lt.ID,
				})
				if err != nil {
					return problem.Internal(err)
				}
				remaining -= requested
				totalAllocated += requested
				succeededOrPendingCount++
				continue
			}

			// External Beneficiary
			b, ok := benMap[rule.DestinationID]
			if !ok || b.Status != domain.BeneficiaryActive {
				reason := "Target beneficiary is paused or deleted"
				nameSnap := "Unavailable Beneficiary"
				subSnap := "External Bank"
				if ok {
					nameSnap = b.Name
					subSnap = b.BankName + " • " + security.MaskIdentifier(b.AccountNumber)
				}
				_, _ = s.splitRepo.CreateExecutionItem(ctx, tx, domain.SplitExecutionItem{
					ExecutionID:                createdExec.ID,
					SplitRuleID:                &rule.ID,
					RuleNameSnapshot:           rule.Name,
					DestinationType:            rule.DestinationType,
					DestinationID:              rule.DestinationID,
					DestinationNameSnapshot:    nameSnap,
					DestinationSubtitleSnapshot: subSnap,
					AllocationTypeSnapshot:     rule.AllocationType,
					AllocationValueSnapshot:    allocVal,
					PrioritySnapshot:           rule.Priority,
					RequestedAmountMinor:       requested,
					AllocatedAmountMinor:       0,
					AvailableAtEvaluationMinor: remaining,
					CurrencyCode:               dep.CurrencyCode,
					Status:                     domain.ItemFailed,
					SkipOrFailureReason:        &reason,
				})
				skippedOrFailedCount++
				continue
			}

			if requested > remaining {
				reason := fmt.Sprintf("Skipped — Insufficient Funds (requested %s, available %s)", money.FormatNGN(requested), money.FormatNGN(remaining))
				_, _ = s.splitRepo.CreateExecutionItem(ctx, tx, domain.SplitExecutionItem{
					ExecutionID:                createdExec.ID,
					SplitRuleID:                &rule.ID,
					RuleNameSnapshot:           rule.Name,
					DestinationType:            rule.DestinationType,
					DestinationID:              rule.DestinationID,
					DestinationNameSnapshot:    b.Name,
					DestinationSubtitleSnapshot: b.BankName + " • " + security.MaskIdentifier(b.AccountNumber),
					AllocationTypeSnapshot:     rule.AllocationType,
					AllocationValueSnapshot:    allocVal,
					PrioritySnapshot:           rule.Priority,
					RequestedAmountMinor:       requested,
					AllocatedAmountMinor:       0,
					AvailableAtEvaluationMinor: remaining,
					CurrencyCode:               dep.CurrencyCode,
					Status:                     domain.ItemSkippedInsufficientFunds,
					SkipOrFailureReason:        &reason,
				})
				skippedOrFailedCount++
				continue
			}

			lt, err := s.ledgerSvc.PostBalancedInTx(ctx, tx, PostTransactionRequest{
				IdempotencyKey:  fmt.Sprintf("split-hold:%s:rule:%s", createdExec.ID.String(), rule.ID.String()),
				TransactionType: domain.TxSplitPayoutHold,
				Description:     fmt.Sprintf("Payout to %s (%s)", b.Name, b.BankName),
				CurrencyCode:    dep.CurrencyCode,
				Metadata: map[string]any{
					"executionId":     createdExec.ID.String(),
					"ruleId":          rule.ID.String(),
					"beneficiaryId":   b.ID.String(),
					"destinationName": b.Name,
					"bankName":        b.BankName,
					"maskedAccount":   security.MaskIdentifier(b.AccountNumber),
				},
				Postings: []LedgerPosting{
					{AccountID: salLedgerAcc.ID, Direction: domain.DirectionDebit, Amount: requested},
					{AccountID: pendingPayoutAcc.ID, Direction: domain.DirectionCredit, Amount: requested},
				},
			})
			if err != nil {
				return err
			}

			item, err := s.splitRepo.CreateExecutionItem(ctx, tx, domain.SplitExecutionItem{
				ExecutionID:                createdExec.ID,
				SplitRuleID:                &rule.ID,
				RuleNameSnapshot:           rule.Name,
				DestinationType:            rule.DestinationType,
				DestinationID:              rule.DestinationID,
				DestinationNameSnapshot:    b.Name,
				DestinationSubtitleSnapshot: b.BankName + " • " + security.MaskIdentifier(b.AccountNumber),
				AllocationTypeSnapshot:     rule.AllocationType,
				AllocationValueSnapshot:    allocVal,
				PrioritySnapshot:           rule.Priority,
				RequestedAmountMinor:       requested,
				AllocatedAmountMinor:       requested,
				AvailableAtEvaluationMinor: remaining,
				CurrencyCode:               dep.CurrencyCode,
				Status:                     domain.ItemPendingTransfer,
				LedgerTransactionID:        &lt.ID,
			})
			if err != nil {
				return problem.Internal(err)
			}

			extKey := fmt.Sprintf("split-%s-item-%s", createdExec.ID.String(), item.ID.String())
			extTx, err := s.splitRepo.CreateExternalTransfer(ctx, tx, domain.ExternalTransfer{
				UserID:                  userID,
				ExecutionID:             createdExec.ID,
				ExecutionItemID:         item.ID,
				BeneficiaryID:           b.ID,
				IdempotencyKey:          extKey,
				ProviderName:            "PAYSTACK",
				BankCode:                b.BankCode,
				BankName:                b.BankName,
				AccountNumberSnapshot:   b.AccountNumber,
				AccountNameSnapshot:     b.AccountName,
				Narration:               b.Narration,
				AmountMinor:             requested,
				CurrencyCode:            dep.CurrencyCode,
				Status:                  domain.TransferInitiated,
				HoldLedgerTransactionID: lt.ID,
			})
			if err != nil {
				return problem.Internal(err)
			}

			transfers = append(transfers, extTx)
			remaining -= requested
			totalAllocated += requested
			succeededOrPendingCount++
		}

		if trigger == domain.TriggerManualRunNow && succeededOrPendingCount == 0 {
			return problem.Unprocessable("NO_ELIGIBLE_RULES_FOR_REMAINDER", "Available unallocated salary balance cannot fund any active split rule.")
		}

		newUnallocated := dep.UnallocatedAmountMinor - totalAllocated
		depStatus := domain.DepositConfirmed
		if newUnallocated == 0 {
			depStatus = domain.DepositAllocated
		} else if newUnallocated < dep.AmountMinor {
			depStatus = domain.DepositPartiallyAllocated
		}
		if err := s.splitRepo.UpdateDepositUnallocated(ctx, tx, dep.ID, newUnallocated, depStatus); err != nil {
			return problem.Internal(err)
		}

		execStatus := domain.ExecCompleted
		var completedAt *time.Time
		if len(transfers) > 0 {
			execStatus = domain.ExecInProgress
		} else if succeededOrPendingCount == 0 {
			execStatus = domain.ExecFailed
			t := time.Now().UTC()
			completedAt = &t
		} else if skippedOrFailedCount > 0 {
			execStatus = domain.ExecPartiallyCompleted
			t := time.Now().UTC()
			completedAt = &t
		} else {
			t := time.Now().UTC()
			completedAt = &t
		}

		if err := s.splitRepo.UpdateExecutionStatus(ctx, tx, createdExec.ID, totalAllocated, remaining, execStatus, nil, completedAt); err != nil {
			return problem.Internal(err)
		}
		createdExec.TotalAllocatedMinor = totalAllocated
		createdExec.RemainderMinor = remaining
		createdExec.Status = execStatus
		createdExec.CompletedAt = completedAt
		exec = createdExec

		s.audit.Record(ctx, tx, &userID, string(domain.RoleCustomer), "SPLIT_EXECUTION_PHASE_A", "SPLIT_EXECUTION", exec.ID.String(), map[string]any{
			"trigger":        string(trigger),
			"allocatedMinor": int64(totalAllocated),
			"transfersCount": len(transfers),
		}, nil, nil)
		return nil
	})

	return exec, transfers, alreadyExisted, err
}

func (s *SplitEngine) dispatchTransfersPhaseB(ctx context.Context, exec domain.SplitExecution, transfers []domain.ExternalTransfer) {
	for _, t := range transfers {
		ben, _ := s.destRepo.GetBeneficiaryByIDForUser(ctx, nil, t.UserID, t.BeneficiaryID)
		recCode := ""
		if ben.ProviderRecipientCode != nil {
			recCode = *ben.ProviderRecipientCode
		}
		narration := "PaySplit Salary Payout"
		if t.Narration != nil && *t.Narration != "" {
			narration = *t.Narration
		}

		res, err := s.payment.InitiateTransfer(ctx, domain.TransferRequest{
			IdempotencyReference: t.IdempotencyKey,
			RecipientCode:        recCode,
			BankCode:             t.BankCode,
			AccountNumber:        t.AccountNumberSnapshot,
			AccountName:          t.AccountNameSnapshot,
			AmountMinor:          t.AmountMinor,
			CurrencyCode:         t.CurrencyCode,
			Narration:            narration,
		})
		if err != nil {
			msg := err.Error()
			_ = s.splitRepo.UpdateTransferDispatchState(ctx, nil, t.ID, domain.TransferRetrying, nil, &msg, true)
			continue
		}

		if res.RecipientCode != "" && (ben.ProviderRecipientCode == nil || *ben.ProviderRecipientCode == "") {
			_ = s.destRepo.UpdateBeneficiaryRecipientCode(ctx, nil, t.BeneficiaryID, res.RecipientCode)
		}

		switch res.Status {
		case domain.TransferSuccess:
			_ = s.SettleTransferSuccess(ctx, t.ID, res.ProviderReference, res.GatewayMessage)
		case domain.TransferFailed, domain.TransferReversed:
			_ = s.SettleTransferFailure(ctx, t.ID, res.Status, res.ProviderReference, res.GatewayMessage)
		default:
			var refPtr *string
			if res.ProviderReference != "" {
				refPtr = &res.ProviderReference
			}
			var msgPtr *string
			if res.GatewayMessage != "" {
				msgPtr = &res.GatewayMessage
			}
			_ = s.splitRepo.UpdateTransferDispatchState(ctx, nil, t.ID, res.Status, refPtr, msgPtr, true)
		}
	}

	if refreshed, err := s.recomputeExecutionStatus(ctx, exec.ID); err == nil {
		if refreshed.Status == domain.ExecCompleted || refreshed.Status == domain.ExecPartiallyCompleted || refreshed.Status == domain.ExecFailed {
			s.notif.NotifySplitSummary(ctx, refreshed)
		}
	}
}

// SettleTransferSuccess runs Phase C success settlement idempotently under FOR UPDATE.
func (s *SplitEngine) SettleTransferSuccess(ctx context.Context, transferID uuid.UUID, providerRef, message string) error {
	var execID uuid.UUID
	err := s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		tr, err := s.splitRepo.LockTransferByIDForUpdate(ctx, tx, transferID)
		if err != nil {
			return err
		}
		execID = tr.ExecutionID
		if tr.Status.IsTerminal() {
			return nil
		}

		pendingAcc, err := s.ledgerRepo.EnsureUserAccount(ctx, tx, tr.UserID, domain.LedgerUserPendingPayout, tr.CurrencyCode)
		if err != nil {
			return problem.Internal(err)
		}
		clearingAcc, err := s.ledgerRepo.EnsureSystemAccount(ctx, tx, domain.LedgerPayoutClearing, tr.CurrencyCode)
		if err != nil {
			return problem.Internal(err)
		}

		lt, err := s.ledgerSvc.PostBalancedInTx(ctx, tx, PostTransactionRequest{
			IdempotencyKey:  "split-settle:" + tr.ID.String(),
			TransactionType: domain.TxSplitPayoutSettled,
			Description:     "Settled payout to " + tr.AccountNameSnapshot,
			CurrencyCode:    tr.CurrencyCode,
			Metadata: map[string]any{
				"transferId":  tr.ID.String(),
				"executionId": tr.ExecutionID.String(),
			},
			Postings: []LedgerPosting{
				{AccountID: pendingAcc.ID, Direction: domain.DirectionDebit, Amount: tr.AmountMinor},
				{AccountID: clearingAcc.ID, Direction: domain.DirectionCredit, Amount: tr.AmountMinor},
			},
		})
		if err != nil {
			return err
		}

		var refPtr *string
		if providerRef != "" {
			refPtr = &providerRef
		}
		var msgPtr *string
		if message != "" {
			msgPtr = &message
		}
		if err := s.splitRepo.MarkTransferFinalized(ctx, tx, tr.ID, domain.TransferSuccess, lt.ID, refPtr, msgPtr); err != nil {
			return problem.Internal(err)
		}
		if err := s.splitRepo.UpdateExecutionItemOutcome(ctx, tx, tr.ExecutionItemID, domain.ItemCompleted, tr.AmountMinor, &lt.ID, nil); err != nil {
			return problem.Internal(err)
		}
		return nil
	})
	if err == nil && execID != uuid.Nil {
		_, _ = s.recomputeExecutionStatus(ctx, execID)
	}
	return err
}

// SettleTransferFailure runs Phase C failure/reversal settlement, restoring unallocated salary deposit funds.
func (s *SplitEngine) SettleTransferFailure(ctx context.Context, transferID uuid.UUID, finalStatus domain.TransferStatus, providerRef, message string) error {
	if finalStatus != domain.TransferFailed && finalStatus != domain.TransferReversed {
		finalStatus = domain.TransferFailed
	}

	var notifiedTransfer *domain.ExternalTransfer
	var execID uuid.UUID
	err := s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		tr, err := s.splitRepo.LockTransferByIDForUpdate(ctx, tx, transferID)
		if err != nil {
			return err
		}
		execID = tr.ExecutionID
		if tr.Status.IsTerminal() {
			return nil
		}

		pendingAcc, err := s.ledgerRepo.EnsureUserAccount(ctx, tx, tr.UserID, domain.LedgerUserPendingPayout, tr.CurrencyCode)
		if err != nil {
			return problem.Internal(err)
		}
		salAcc, err := s.ledgerRepo.EnsureUserAccount(ctx, tx, tr.UserID, domain.LedgerUserSalary, tr.CurrencyCode)
		if err != nil {
			return problem.Internal(err)
		}

		lt, err := s.ledgerSvc.PostBalancedInTx(ctx, tx, PostTransactionRequest{
			IdempotencyKey:  "split-reverse:" + tr.ID.String(),
			TransactionType: domain.TxSplitPayoutReverse,
			Description:     "Reversed failed payout to " + tr.AccountNameSnapshot,
			CurrencyCode:    tr.CurrencyCode,
			Metadata: map[string]any{
				"transferId":      tr.ID.String(),
				"executionId":     tr.ExecutionID.String(),
				"destinationName": tr.AccountNameSnapshot,
				"reason":          message,
			},
			Postings: []LedgerPosting{
				{AccountID: pendingAcc.ID, Direction: domain.DirectionDebit, Amount: tr.AmountMinor},
				{AccountID: salAcc.ID, Direction: domain.DirectionCredit, Amount: tr.AmountMinor},
			},
		})
		if err != nil {
			return err
		}

		// Restore unallocated amount on the originating salary deposit.
		execRec, err := s.splitRepo.GetExecutionByID(ctx, tx, tr.ExecutionID)
		if err == nil {
			if dep, dErr := s.splitRepo.LockDepositForUpdate(ctx, tx, execRec.SalaryDepositID); dErr == nil {
				restored := dep.UnallocatedAmountMinor + tr.AmountMinor
				if restored > dep.AmountMinor {
					restored = dep.AmountMinor
				}
				depStatus := domain.DepositPartiallyAllocated
				if restored == dep.AmountMinor {
					depStatus = domain.DepositConfirmed
				}
				_ = s.splitRepo.UpdateDepositUnallocated(ctx, tx, dep.ID, restored, depStatus)
			}
		}

		var refPtr *string
		if providerRef != "" {
			refPtr = &providerRef
		}
		if message == "" {
			message = "External transfer failed"
		}
		if err := s.splitRepo.MarkTransferFinalized(ctx, tx, tr.ID, finalStatus, lt.ID, refPtr, &message); err != nil {
			return problem.Internal(err)
		}
		itemStatus := domain.ItemFailed
		if finalStatus == domain.TransferReversed {
			itemStatus = domain.ItemReversed
		}
		if err := s.splitRepo.UpdateExecutionItemOutcome(ctx, tx, tr.ExecutionItemID, itemStatus, 0, &lt.ID, &message); err != nil {
			return problem.Internal(err)
		}
		notifiedTransfer = &tr
		return nil
	})
	if err == nil {
		if execID != uuid.Nil {
			_, _ = s.recomputeExecutionStatus(ctx, execID)
		}
		if notifiedTransfer != nil {
			s.notif.NotifyTransferFailed(ctx, *notifiedTransfer, message)
		}
	}
	return err
}

func (s *SplitEngine) SettleTransferByReference(ctx context.Context, reference string, status domain.TransferStatus, providerRef, message string) error {
	var trID uuid.UUID
	err := s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		tr, err := s.splitRepo.LockTransferByReferenceForUpdate(ctx, tx, reference)
		if err != nil {
			return err
		}
		trID = tr.ID
		return nil
	})
	if err != nil {
		return err
	}
	if status == domain.TransferSuccess {
		return s.SettleTransferSuccess(ctx, trID, providerRef, message)
	}
	return s.SettleTransferFailure(ctx, trID, status, providerRef, message)
}

func (s *SplitEngine) ReconcilePendingTransfers(ctx context.Context) error {
	stale, err := s.splitRepo.ListStalePendingTransfers(ctx, time.Now().UTC().Add(-1*time.Minute), 50)
	if err != nil {
		return err
	}
	for _, tr := range stale {
		if tr.ProviderReference == nil || *tr.ProviderReference == "" {
			if exec, eErr := s.splitRepo.GetExecutionByID(ctx, nil, tr.ExecutionID); eErr == nil {
				s.dispatchTransfersPhaseB(ctx, exec, []domain.ExternalTransfer{tr})
			}
			continue
		}
		res, gErr := s.payment.GetTransferStatus(ctx, tr.IdempotencyKey)
		if gErr != nil {
			continue
		}
		switch res.Status {
		case domain.TransferSuccess:
			_ = s.SettleTransferSuccess(ctx, tr.ID, res.ProviderReference, res.GatewayMessage)
		case domain.TransferFailed, domain.TransferReversed:
			_ = s.SettleTransferFailure(ctx, tr.ID, res.Status, res.ProviderReference, res.GatewayMessage)
		default:
			_ = s.splitRepo.UpdateTransferDispatchState(ctx, nil, tr.ID, domain.TransferPending, nil, nil, true)
		}
	}
	return nil
}

func (s *SplitEngine) RecoverStuckSplits(ctx context.Context) error {
	stuck, err := s.splitRepo.ListStuckExecutions(ctx, time.Now().UTC().Add(-5*time.Minute), 25)
	if err != nil {
		return err
	}
	for _, exec := range stuck {
		transfers, err := s.splitRepo.ListTransfersByExecutionID(ctx, nil, exec.ID)
		if err != nil {
			continue
		}
		var unsubmitted []domain.ExternalTransfer
		for _, t := range transfers {
			if t.Status == domain.TransferInitiated && (t.ProviderReference == nil || *t.ProviderReference == "") {
				unsubmitted = append(unsubmitted, t)
			}
		}
		if len(unsubmitted) > 0 {
			s.dispatchTransfersPhaseB(ctx, exec, unsubmitted)
		} else {
			_, _ = s.recomputeExecutionStatus(ctx, exec.ID)
		}
	}
	return nil
}

func (s *SplitEngine) recomputeExecutionStatus(ctx context.Context, execID uuid.UUID) (domain.SplitExecution, error) {
	exec, err := s.splitRepo.GetExecutionByID(ctx, nil, execID)
	if err != nil {
		return domain.SplitExecution{}, err
	}
	items, err := s.splitRepo.ListItemsByExecutionID(ctx, nil, execID)
	if err != nil {
		return domain.SplitExecution{}, err
	}

	var totalAllocated money.MinorUnits
	var pendingCount, completedCount, failedOrSkippedCount int
	for _, it := range items {
		switch it.Status {
		case domain.ItemCompleted:
			totalAllocated += it.AllocatedAmountMinor
			completedCount++
		case domain.ItemPendingTransfer, domain.ItemRetrying:
			totalAllocated += it.AllocatedAmountMinor
			pendingCount++
		case domain.ItemSkippedInsufficientFunds, domain.ItemFailed, domain.ItemReversed:
			failedOrSkippedCount++
		}
	}

	remainder := exec.AvailableBeforeMinor - totalAllocated
	if remainder < 0 {
		remainder = 0
	}

	nextStatus := exec.Status
	var completedAt *time.Time
	if pendingCount > 0 {
		nextStatus = domain.ExecInProgress
	} else {
		now := time.Now().UTC()
		completedAt = &now
		if completedCount == 0 {
			nextStatus = domain.ExecFailed
		} else if failedOrSkippedCount > 0 {
			nextStatus = domain.ExecPartiallyCompleted
		} else {
			nextStatus = domain.ExecCompleted
		}
	}

	if err := s.splitRepo.UpdateExecutionStatus(ctx, nil, exec.ID, totalAllocated, remainder, nextStatus, nil, completedAt); err != nil {
		return domain.SplitExecution{}, err
	}
	exec.TotalAllocatedMinor = totalAllocated
	exec.RemainderMinor = remainder
	exec.Status = nextStatus
	exec.CompletedAt = completedAt
	return exec, nil
}

func (s *SplitEngine) ListHistory(ctx context.Context, userID uuid.UUID, status string, page, size int) (SplitHistoryPageResponse, error) {
	if page < 0 {
		page = 0
	}
	if size < 1 {
		size = 10
	}
	if size > 50 {
		size = 50
	}
	execs, total, err := s.splitRepo.ListExecutionsByUser(ctx, userID, status, page, size)
	if err != nil {
		return SplitHistoryPageResponse{}, problem.Internal(err)
	}
	ids := make([]uuid.UUID, 0, len(execs))
	for _, e := range execs {
		ids = append(ids, e.ID)
	}
	counts, _ := s.splitRepo.CountItemsByExecutionIDs(ctx, ids)

	items := make([]SplitExecutionSummaryView, 0, len(execs))
	for _, e := range execs {
		items = append(items, SplitExecutionSummaryView{
			ID:                   e.ID,
			SalaryDepositID:      e.SalaryDepositID,
			TriggerType:          e.TriggerType,
			BaseSalaryMinor:      e.BaseSalaryMinor,
			AvailableBeforeMinor: e.AvailableBeforeMinor,
			TotalAllocatedMinor:  e.TotalAllocatedMinor,
			RemainderMinor:       e.RemainderMinor,
			CurrencyCode:         e.CurrencyCode,
			Status:               e.Status,
			ItemCount:            counts[e.ID],
			StartedAt:            e.StartedAt,
			CompletedAt:          e.CompletedAt,
		})
	}
	totalPages := int((total + int64(size) - 1) / int64(size))
	return SplitHistoryPageResponse{
		Items:      items,
		Page:       page,
		Size:       size,
		TotalItems: total,
		TotalPages: totalPages,
	}, nil
}

func (s *SplitEngine) GetExecutionDetail(ctx context.Context, userID, executionID uuid.UUID) (SplitExecutionDetailResponse, error) {
	exec, err := s.splitRepo.GetExecutionByID(ctx, nil, executionID)
	if err != nil || exec.UserID != userID {
		return SplitExecutionDetailResponse{}, problem.NotFound("SPLIT_EXECUTION_NOT_FOUND", "Split execution not found.")
	}
	return s.BuildExecutionDetail(ctx, exec)
}

func (s *SplitEngine) BuildExecutionDetail(ctx context.Context, exec domain.SplitExecution) (SplitExecutionDetailResponse, error) {
	items, err := s.splitRepo.ListItemsByExecutionID(ctx, nil, exec.ID)
	if err != nil {
		return SplitExecutionDetailResponse{}, problem.Internal(err)
	}
	transfers, _ := s.splitRepo.ListTransfersByExecutionID(ctx, nil, exec.ID)
	trByItem := make(map[uuid.UUID]domain.ExternalTransfer, len(transfers))
	for _, t := range transfers {
		trByItem[t.ExecutionItemID] = t
	}

	itemViews := make([]SplitExecutionItemView, 0, len(items))
	for _, it := range items {
		v := SplitExecutionItemView{
			ID:                         it.ID,
			SplitRuleID:                it.SplitRuleID,
			RuleName:                   it.RuleNameSnapshot,
			DestinationType:            it.DestinationType,
			DestinationID:              it.DestinationID,
			DestinationName:            it.DestinationNameSnapshot,
			DestinationSubtitle:        it.DestinationSubtitleSnapshot,
			AllocationType:             it.AllocationTypeSnapshot,
			AllocationValue:            it.AllocationValueSnapshot,
			Priority:                   it.PrioritySnapshot,
			RequestedAmountMinor:       it.RequestedAmountMinor,
			AllocatedAmountMinor:       it.AllocatedAmountMinor,
			AvailableAtEvaluationMinor: it.AvailableAtEvaluationMinor,
			Status:                     it.Status,
			SkipOrFailureReason:        it.SkipOrFailureReason,
		}
		if tr, ok := trByItem[it.ID]; ok {
			st := tr.Status
			v.TransferStatus = &st
			v.TransferProviderReference = tr.ProviderReference
		}
		itemViews = append(itemViews, v)
	}

	return SplitExecutionDetailResponse{
		SplitExecutionSummaryView: SplitExecutionSummaryView{
			ID:                   exec.ID,
			SalaryDepositID:      exec.SalaryDepositID,
			TriggerType:          exec.TriggerType,
			BaseSalaryMinor:      exec.BaseSalaryMinor,
			AvailableBeforeMinor: exec.AvailableBeforeMinor,
			TotalAllocatedMinor:  exec.TotalAllocatedMinor,
			RemainderMinor:       exec.RemainderMinor,
			CurrencyCode:         exec.CurrencyCode,
			Status:               exec.Status,
			ItemCount:            len(itemViews),
			StartedAt:            exec.StartedAt,
			CompletedAt:          exec.CompletedAt,
		},
		FailureReason: exec.FailureReason,
		Items:         itemViews,
	}, nil
}
