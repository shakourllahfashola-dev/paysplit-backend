package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/export"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/security"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/repository/postgres"
)

type TransactionService struct {
	userRepo   *postgres.UserRepository
	salaryRepo *postgres.SalaryAccountRepository
	ledgerRepo *postgres.LedgerRepository
	destSvc    *DestinationService
	splitRule  *SplitRuleService
	splitEng   *SplitEngine
	notifRepo  *postgres.NotificationRepository
}

func NewTransactionService(
	userRepo *postgres.UserRepository,
	salaryRepo *postgres.SalaryAccountRepository,
	ledgerRepo *postgres.LedgerRepository,
	destSvc *DestinationService,
	splitRule *SplitRuleService,
	splitEng *SplitEngine,
	notifRepo *postgres.NotificationRepository,
) *TransactionService {
	return &TransactionService{
		userRepo:   userRepo,
		salaryRepo: salaryRepo,
		ledgerRepo: ledgerRepo,
		destSvc:    destSvc,
		splitRule:  splitRule,
		splitEng:   splitEng,
		notifRepo:  notifRepo,
	}
}

type TransactionSummaryView struct {
	ID              uuid.UUID                    `json:"id"`
	ReferenceCode   string                       `json:"referenceCode"`
	TransactionType domain.LedgerTransactionType `json:"transactionType"`
	Category        string                       `json:"category"`
	Direction       string                       `json:"direction"`
	Description     string                       `json:"description"`
	DestinationName *string                      `json:"destinationName,omitempty"`
	AmountMinor     money.MinorUnits             `json:"amountMinor"`
	SignedMinor     money.MinorUnits             `json:"signedAmountMinor"`
	CurrencyCode    string                       `json:"currencyCode"`
	Status          string                       `json:"status"`
	ProviderRef     *string                      `json:"providerReference,omitempty"`
	FailureReason   *string                      `json:"failureReason,omitempty"`
	CreatedAt       time.Time                    `json:"createdAt"`
}

type TransactionPageResponse struct {
	Items             []TransactionSummaryView `json:"items"`
	Page              int                      `json:"page"`
	Size              int                      `json:"size"`
	TotalItems        int64                    `json:"totalItems"`
	TotalPages        int                      `json:"totalPages"`
	TotalInflowMinor  money.MinorUnits         `json:"totalInflowMinor"`
	TotalOutflowMinor money.MinorUnits         `json:"totalOutflowMinor"`
	NetMinor          money.MinorUnits         `json:"netMinor"`
}

type TransactionReceiptResponse struct {
	TransactionSummaryView
	Metadata      map[string]any             `json:"metadata"`
	LedgerEntries []export.ReceiptLedgerLine `json:"ledgerEntries"`
}

func toTransactionSummaryView(r postgres.UserTransactionRow) TransactionSummaryView {
	direction := "OUTFLOW"
	signed := -r.AmountMinor
	cat := "OUTFLOW"
	switch r.TransactionType {
	case domain.TxSalaryDeposit:
		direction = "INFLOW"
		signed = r.AmountMinor
		cat = "SALARY"
	case domain.TxSplitPayoutReverse:
		direction = "INFLOW"
		signed = r.AmountMinor
		cat = "REVERSAL"
	case domain.TxSplitAllocation:
		cat = "WALLET"
	case domain.TxWalletMoveToSalary:
		cat = "WALLET_MOVE"
	case domain.TxSplitPayoutHold:
		cat = "BENEFICIARY"
	}

	status := "COMPLETED"
	if r.TransferStatus != nil {
		switch *r.TransferStatus {
		case domain.TransferInitiated, domain.TransferPending, domain.TransferRetrying:
			status = string(*r.TransferStatus)
		case domain.TransferFailed:
			status = "FAILED"
		case domain.TransferReversed:
			status = "REVERSED"
		}
	} else if r.TransactionType == domain.TxSplitPayoutReverse {
		status = "REVERSED"
	}

	var destName *string
	if v, ok := r.Metadata["destinationName"].(string); ok && v != "" {
		destName = &v
	} else if v, ok := r.Metadata["walletName"].(string); ok && v != "" {
		destName = &v
	}

	return TransactionSummaryView{
		ID:              r.ID,
		ReferenceCode:   r.ReferenceCode,
		TransactionType: r.TransactionType,
		Category:        cat,
		Direction:       direction,
		Description:     r.Description,
		DestinationName: destName,
		AmountMinor:     r.AmountMinor,
		SignedMinor:     signed,
		CurrencyCode:    r.CurrencyCode,
		Status:          status,
		ProviderRef:     r.ProviderRef,
		FailureReason:   r.GatewayMessage,
		CreatedAt:       r.CreatedAt,
	}
}

func parseDateRange(fromStr, toStr string) (*time.Time, *time.Time, error) {
	var fromPtr, toPtr *time.Time
	if strings.TrimSpace(fromStr) != "" {
		t, err := time.Parse("2006-01-02", strings.TrimSpace(fromStr))
		if err != nil {
			return nil, nil, problem.BadRequest("INVALID_DATE_RANGE", "from must follow YYYY-MM-DD format.")
		}
		u := t.UTC()
		fromPtr = &u
	}
	if strings.TrimSpace(toStr) != "" {
		t, err := time.Parse("2006-01-02", strings.TrimSpace(toStr))
		if err != nil {
			return nil, nil, problem.BadRequest("INVALID_DATE_RANGE", "to must follow YYYY-MM-DD format.")
		}
		u := t.UTC().AddDate(0, 0, 1) // inclusive end date
		toPtr = &u
	}
	return fromPtr, toPtr, nil
}

func (s *TransactionService) List(ctx context.Context, userID uuid.UUID, scope, status, search, fromStr, toStr string, page, size int) (TransactionPageResponse, error) {
	if page < 0 {
		page = 0
	}
	if size < 1 {
		size = 10
	}
	if size > 50 {
		size = 50
	}
	fromPtr, toPtr, err := parseDateRange(fromStr, toStr)
	if err != nil {
		return TransactionPageResponse{}, err
	}

	rows, total, totals, err := s.ledgerRepo.ListUserTransactions(ctx, userID, postgres.TransactionFilter{
		Scope:  scope,
		Status: status,
		Search: search,
		From:   fromPtr,
		To:     toPtr,
	}, page, size)
	if err != nil {
		return TransactionPageResponse{}, problem.Internal(err)
	}

	items := make([]TransactionSummaryView, 0, len(rows))
	for _, r := range rows {
		items = append(items, toTransactionSummaryView(r))
	}
	totalPages := int((total + int64(size) - 1) / int64(size))
	return TransactionPageResponse{
		Items:             items,
		Page:              page,
		Size:              size,
		TotalItems:        total,
		TotalPages:        totalPages,
		TotalInflowMinor:  totals.TotalInflowMinor,
		TotalOutflowMinor: totals.TotalOutflowMinor,
		NetMinor:          totals.NetMinor,
	}, nil
}

func (s *TransactionService) GetReceipt(ctx context.Context, userID, txID uuid.UUID) (TransactionReceiptResponse, error) {
	owns, err := s.ledgerRepo.UserOwnsTransaction(ctx, userID, txID)
	if err != nil || !owns {
		return TransactionReceiptResponse{}, problem.NotFound("TRANSACTION_NOT_FOUND", "Transaction not found.")
	}
	lt, err := s.ledgerRepo.GetTransactionByID(ctx, nil, txID)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return TransactionReceiptResponse{}, problem.NotFound("TRANSACTION_NOT_FOUND", "Transaction not found.")
		}
		return TransactionReceiptResponse{}, problem.Internal(err)
	}
	entries, err := s.ledgerRepo.ListEntriesByTransactionID(ctx, txID)
	if err != nil {
		return TransactionReceiptResponse{}, problem.Internal(err)
	}
	var maxAmt money.MinorUnits
	curr := money.DefaultCurrency
	lines := make([]export.ReceiptLedgerLine, 0, len(entries))
	for _, e := range entries {
		if e.AmountMinor > maxAmt {
			maxAmt = e.AmountMinor
		}
		curr = e.CurrencyCode
		lines = append(lines, export.ReceiptLedgerLine{
			AccountType:  string(e.AccountType),
			Direction:    string(e.Direction),
			AmountMinor:  e.AmountMinor,
			CurrencyCode: e.CurrencyCode,
		})
	}
	summary := toTransactionSummaryView(postgres.UserTransactionRow{
		ID:              lt.ID,
		ReferenceCode:   lt.ReferenceCode,
		TransactionType: lt.TransactionType,
		Description:     lt.Description,
		Metadata:        lt.Metadata,
		AmountMinor:     maxAmt,
		CurrencyCode:    curr,
		CreatedAt:       lt.CreatedAt,
	})
	return TransactionReceiptResponse{
		TransactionSummaryView: summary,
		Metadata:               lt.Metadata,
		LedgerEntries:          lines,
	}, nil
}

func (s *TransactionService) GenerateReceiptPDF(ctx context.Context, userID, txID uuid.UUID) (filename string, pdfBytes []byte, err error) {
	rec, err := s.GetReceipt(ctx, userID, txID)
	if err != nil {
		return "", nil, err
	}
	user, err := s.userRepo.GetByID(ctx, nil, userID)
	if err != nil {
		return "", nil, problem.NotFound("USER_NOT_FOUND", "User not found.")
	}

	pdfBytes, err = export.GenerateTransactionReceiptPDF(export.ReceiptInput{
		ReferenceCode:   rec.ReferenceCode,
		TransactionType: string(rec.TransactionType),
		Status:          rec.Status,
		Description:     rec.Description,
		AmountMinor:     rec.AmountMinor,
		CurrencyCode:    rec.CurrencyCode,
		CreatedAt:       rec.CreatedAt,
		CustomerName:    strings.TrimSpace(user.FirstName + " " + user.LastName),
		CustomerEmail:   user.Email,
		LedgerLines:     rec.LedgerEntries,
	})
	if err != nil {
		return "", nil, problem.Internal(err)
	}
	return "paysplit-receipt-" + rec.ReferenceCode + ".pdf", pdfBytes, nil
}

func (s *TransactionService) buildStatementInput(ctx context.Context, userID uuid.UUID, scope, fromStr, toStr string) (export.StatementInput, error) {
	fromPtr, toPtr, err := parseDateRange(fromStr, toStr)
	if err != nil {
		return export.StatementInput{}, err
	}
	user, err := s.userRepo.GetByID(ctx, nil, userID)
	if err != nil {
		return export.StatementInput{}, problem.NotFound("USER_NOT_FOUND", "User not found.")
	}
	maskedAcct := "Not Provisioned"
	if sal, err := s.salaryRepo.GetByUserID(ctx, nil, userID); err == nil {
		maskedAcct = sal.BankName + " " + security.MaskIdentifier(sal.AccountNumber)
	}

	rows, _, totals, err := s.ledgerRepo.ListUserTransactions(ctx, userID, postgres.TransactionFilter{
		Scope: scope,
		From:  fromPtr,
		To:    toPtr,
	}, 0, 500)
	if err != nil {
		return export.StatementInput{}, problem.Internal(err)
	}

	stmtRows := make([]export.StatementRow, 0, len(rows))
	for _, r := range rows {
		view := toTransactionSummaryView(r)
		stmtRows = append(stmtRows, export.StatementRow{
			Date:          view.CreatedAt,
			ReferenceCode: view.ReferenceCode,
			Type:          string(view.TransactionType),
			Description:     view.Description,
			Status:        view.Status,
			SignedMinor:   view.SignedMinor,
			CurrencyCode:  view.CurrencyCode,
		})
	}

	period := "All Time"
	if fromStr != "" || toStr != "" {
		period = strings.TrimSpace(fromStr) + " to " + strings.TrimSpace(toStr)
	}

	return export.StatementInput{
		CustomerName:      strings.TrimSpace(user.FirstName + " " + user.LastName),
		CustomerEmail:     user.Email,
		MaskedAccount:     maskedAcct,
		PeriodLabel:       period,
		TotalInflowMinor:  totals.TotalInflowMinor,
		TotalOutflowMinor: totals.TotalOutflowMinor,
		NetMinor:          totals.NetMinor,
		Rows:              stmtRows,
	}, nil
}

func (s *TransactionService) GenerateStatementCSV(ctx context.Context, userID uuid.UUID, scope, fromStr, toStr string) ([]byte, error) {
	in, err := s.buildStatementInput(ctx, userID, scope, fromStr, toStr)
	if err != nil {
		return nil, err
	}
	raw, err := export.GenerateStatementCSV(in)
	if err != nil {
		return nil, problem.Internal(err)
	}
	return raw, nil
}

func (s *TransactionService) GenerateStatementPDF(ctx context.Context, userID uuid.UUID, scope, fromStr, toStr string) ([]byte, error) {
	in, err := s.buildStatementInput(ctx, userID, scope, fromStr, toStr)
	if err != nil {
		return nil, err
	}
	raw, err := export.GenerateStatementPDF(in)
	if err != nil {
		return nil, problem.Internal(err)
	}
	return raw, nil
}

func (s *TransactionService) ExportUserData(ctx context.Context, userID uuid.UUID) (map[string]any, error) {
	user, err := s.userRepo.GetByID(ctx, nil, userID)
	if err != nil {
		return nil, problem.NotFound("USER_NOT_FOUND", "User not found.")
	}
	var salMasked map[string]any
	if sal, err := s.salaryRepo.GetByUserID(ctx, nil, userID); err == nil {
		salMasked = map[string]any{
			"bankName":            sal.BankName,
			"maskedAccountNumber": security.MaskIdentifier(sal.AccountNumber),
			"accountName":         sal.AccountName,
			"status":              sal.Status,
			"employerName":        sal.EmployerName,
			"expectedSalaryMinor": sal.ExpectedSalaryMinor,
			"expectedSalaryDay":   sal.ExpectedSalaryDay,
		}
	}
	wallets, _ := s.destSvc.ListWallets(ctx, userID)
	beneficiaries, _ := s.destSvc.ListBeneficiaries(ctx, userID)
	splitOverview, _ := s.splitRule.GetOverview(ctx, userID, "ALL", "")
	splitHist, _ := s.splitEng.ListHistory(ctx, userID, "ALL", 0, 50)
	notifs, _, _ := s.notifRepo.ListRecentByUser(ctx, userID, 50)
	prefs, _ := s.notifRepo.GetPreferences(ctx, userID)

	return map[string]any{
		"exportedAt":              time.Now().UTC().Format(time.RFC3339),
		"profile":                 toUserProfileView(user),
		"salaryAccount":           salMasked,
		"wallets":                 wallets,
		"beneficiaries":           beneficiaries,
		"splitRules":              splitOverview.Rules,
		"splitHistory":            splitHist.Items,
		"notifications":           notifs,
		"notificationPreferences": prefs,
	}, nil
}
