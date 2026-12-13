package service

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/config"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/db"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/repository/postgres"
)

type AdminService struct {
	cfg        config.Config
	txMgr      *db.TxManager
	userRepo   *postgres.UserRepository
	tokRepo    *postgres.AuthTokenRepository
	kycRepo    *postgres.KYCRepository
	salaryRepo *postgres.SalaryAccountRepository
	ledgerRepo *postgres.LedgerRepository
	destSvc    *DestinationService
	splitRepo  *postgres.SplitRepository
	splitRule  *SplitRuleService
	splitEng   *SplitEngine
	onboarding *OnboardingService
	adminRepo  *postgres.AdminRepository
	auditRepo  *postgres.AuditRepository
	notif      *NotificationService
	audit      *AuditService
	payment    domain.PaymentGateway
	kyc        domain.KYCVerifier
	email      domain.EmailSender
}

func NewAdminService(
	cfg config.Config,
	txMgr *db.TxManager,
	userRepo *postgres.UserRepository,
	tokRepo *postgres.AuthTokenRepository,
	kycRepo *postgres.KYCRepository,
	salaryRepo *postgres.SalaryAccountRepository,
	ledgerRepo *postgres.LedgerRepository,
	destSvc *DestinationService,
	splitRepo *postgres.SplitRepository,
	splitRule *SplitRuleService,
	splitEng *SplitEngine,
	onboarding *OnboardingService,
	adminRepo *postgres.AdminRepository,
	auditRepo *postgres.AuditRepository,
	notif *NotificationService,
	audit *AuditService,
	payment domain.PaymentGateway,
	kyc domain.KYCVerifier,
	email domain.EmailSender,
) *AdminService {
	return &AdminService{
		cfg:        cfg,
		txMgr:      txMgr,
		userRepo:   userRepo,
		tokRepo:    tokRepo,
		kycRepo:    kycRepo,
		salaryRepo: salaryRepo,
		ledgerRepo: ledgerRepo,
		destSvc:    destSvc,
		splitRepo:  splitRepo,
		splitRule:  splitRule,
		splitEng:   splitEng,
		onboarding: onboarding,
		adminRepo:  adminRepo,
		auditRepo:  auditRepo,
		notif:      notif,
		audit:      audit,
		payment:    payment,
		kyc:        kyc,
		email:      email,
	}
}

type AdminCustomerSummaryView struct {
	ID            uuid.UUID        `json:"id"`
	FirstName     string           `json:"firstName"`
	LastName      string           `json:"lastName"`
	Email         string           `json:"email"`
	PhoneNumber   *string          `json:"phoneNumber"`
	CountryCode   *string          `json:"countryCode"`
	KYCStatus     domain.KYCStatus `json:"kycStatus"`
	EmailVerified bool             `json:"emailVerified"`
	Active        bool             `json:"active"`
	HasSalaryAcct bool             `json:"hasSalaryAccount"`
	CreatedAt     time.Time        `json:"createdAt"`
}

type AdminOverviewResponse struct {
	TotalUsers                int64                          `json:"totalUsers"`
	VerifiedUsers             int64                          `json:"verifiedUsers"`
	PendingVerificationUsers  int64                          `json:"pendingVerificationUsers"`
	SuspendedUsers            int64                          `json:"suspendedUsers"`
	TotalSalaryPaidMinor      money.MinorUnits               `json:"totalSalaryPaidMinor"`
	TotalVolumeProcessedMinor money.MinorUnits               `json:"totalVolumeProcessedMinor"`
	PendingTransfersCount     int64                          `json:"pendingTransfersCount"`
	FailedTransfersCount      int64                          `json:"failedTransfersCount"`
	FailedWebhooksCount       int64                          `json:"failedWebhooksCount"`
	RecentUsers               []AdminCustomerSummaryView     `json:"recentUsers"`
	RecentSalaryPayments      []postgres.RecentSalaryPayment `json:"recentSalaryPayments"`
}

type AdminUsersPageResponse struct {
	Items      []AdminCustomerSummaryView `json:"items"`
	Page       int                        `json:"page"`
	Size       int                        `json:"size"`
	TotalItems int64                      `json:"totalItems"`
	TotalPages int                        `json:"totalPages"`
}

type AdminUserDetailResponse struct {
	User              AdminCustomerSummaryView    `json:"user"`
	LatestKYC         *KYCSummaryView             `json:"latestKyc"`
	SalaryAccount     *SalaryAccountSummary       `json:"salaryAccount"`
	SalaryBalance     money.MinorUnits            `json:"salaryBalanceMinor"`
	Wallets           []WalletSummaryView         `json:"wallets"`
	Beneficiaries     []BeneficiaryView           `json:"beneficiaries"`
	SplitRules        []SplitRuleView             `json:"splitRules"`
	RecentDeposits    []domain.SalaryDeposit      `json:"recentDeposits"`
	RecentExecutions  []SplitExecutionSummaryView `json:"recentExecutions"`
}

type AdminTestPayInView struct {
	ID                    uuid.UUID        `json:"id"`
	AdminUserID           uuid.UUID        `json:"adminUserId"`
	TargetUserID          uuid.UUID        `json:"targetUserId"`
	TargetCustomerName    string           `json:"targetCustomerName"`
	TargetCustomerEmail   string           `json:"targetCustomerEmail"`
	SalaryAccountID       uuid.UUID        `json:"salaryAccountId"`
	SalaryDepositID       uuid.UUID        `json:"salaryDepositId"`
	SplitExecutionID      *uuid.UUID       `json:"splitExecutionId"`
	ProviderReference     string           `json:"providerReference"`
	SenderName            string           `json:"senderName"`
	AmountMinor           money.MinorUnits `json:"amountMinor"`
	CurrencyCode          string           `json:"currencyCode"`
	TriggerAutoSplit      bool             `json:"triggerAutoSplit"`
	Status                string           `json:"status"`
	ExecutionStatus       *string          `json:"executionStatus"`
	Notes                 *string          `json:"notes"`
	CreatedAt             time.Time        `json:"createdAt"`
}

type AdminTestPayInPageResponse struct {
	Items      []AdminTestPayInView `json:"items"`
	Page       int                  `json:"page"`
	Size       int                  `json:"size"`
	TotalItems int64                `json:"totalItems"`
	TotalPages int                  `json:"totalPages"`
}

type AdminGlobalTransactionView struct {
	ID              uuid.UUID                    `json:"id"`
	ReferenceCode   string                       `json:"referenceCode"`
	TransactionType domain.LedgerTransactionType `json:"transactionType"`
	Description     string                       `json:"description"`
	AmountMinor     money.MinorUnits             `json:"amountMinor"`
	CurrencyCode    string                       `json:"currencyCode"`
	CustomerID      *uuid.UUID                   `json:"customerId"`
	CustomerEmail   *string                      `json:"customerEmail"`
	CustomerName    *string                      `json:"customerName"`
	Status          string                       `json:"status"`
	CreatedAt       time.Time                    `json:"createdAt"`
}

type AdminTransactionsPageResponse struct {
	Items      []AdminGlobalTransactionView `json:"items"`
	Page       int                          `json:"page"`
	Size       int                          `json:"size"`
	TotalItems int64                        `json:"totalItems"`
	TotalPages int                          `json:"totalPages"`
}

type AdminAuditLogPageResponse struct {
	Items      []domain.AuditLog `json:"items"`
	Page       int               `json:"page"`
	Size       int               `json:"size"`
	TotalItems int64             `json:"totalItems"`
	TotalPages int               `json:"totalPages"`
}

type AdminSystemStatusResponse struct {
	PaystackConfigured     bool                  `json:"paystackConfigured"`
	DojahConfigured        bool                  `json:"dojahConfigured"`
	EmailProvider          string                `json:"emailProvider"`
	EmailConfigured        bool                  `json:"emailConfigured"`
	DefaultCurrency        string                `json:"defaultCurrency"`
	DefaultTimezone        string                `json:"defaultTimezone"`
	TotalWebhooksCount     int64                 `json:"totalWebhooksCount"`
	FailedWebhooksCount    int64                 `json:"failedWebhooksCount"`
	PendingTransfersCount  int64                 `json:"pendingTransfersCount"`
	FailedTransfersCount   int64                 `json:"failedTransfersCount"`
	RecentWebhooks         []domain.WebhookEvent `json:"recentWebhooks"`
}

func (s *AdminService) toCustomerSummaries(ctx context.Context, users []domain.User) []AdminCustomerSummaryView {
	out := make([]AdminCustomerSummaryView, 0, len(users))
	for _, u := range users {
		_, err := s.salaryRepo.GetByUserID(ctx, nil, u.ID)
		out = append(out, AdminCustomerSummaryView{
			ID:            u.ID,
			FirstName:     u.FirstName,
			LastName:      u.LastName,
			Email:         u.Email,
			PhoneNumber:   u.PhoneNumber,
			CountryCode:   u.CountryCode,
			KYCStatus:     u.KYCStatus,
			EmailVerified: u.EmailVerified,
			Active:        u.Active,
			HasSalaryAcct: err == nil,
			CreatedAt:     u.CreatedAt,
		})
	}
	return out
}

func (s *AdminService) GetOverview(ctx context.Context) (AdminOverviewResponse, error) {
	uCounts, err := s.userRepo.CountCustomerStats(ctx)
	if err != nil {
		return AdminOverviewResponse{}, problem.Internal(err)
	}
	pStats, err := s.adminRepo.GetPlatformStats(ctx)
	if err != nil {
		return AdminOverviewResponse{}, problem.Internal(err)
	}
	recentUsersRaw, _, err := s.userRepo.ListCustomers(ctx, "", "ALL", "ALL", 0, 7)
	if err != nil {
		return AdminOverviewResponse{}, problem.Internal(err)
	}
	recentPayins, err := s.adminRepo.ListRecentSalaryPayments(ctx, 7)
	if err != nil {
		return AdminOverviewResponse{}, problem.Internal(err)
	}

	return AdminOverviewResponse{
		TotalUsers:                uCounts.TotalUsers,
		VerifiedUsers:             uCounts.VerifiedUsers,
		PendingVerificationUsers:  uCounts.PendingVerificationUsers,
		SuspendedUsers:            uCounts.SuspendedUsers,
		TotalSalaryPaidMinor:      pStats.TotalSalaryPaidMinor,
		TotalVolumeProcessedMinor: pStats.TotalVolumeProcessedMinor,
		PendingTransfersCount:     pStats.PendingTransfersCount,
		FailedTransfersCount:      pStats.FailedTransfersCount,
		FailedWebhooksCount:       pStats.FailedWebhooksCount,
		RecentUsers:               s.toCustomerSummaries(ctx, recentUsersRaw),
		RecentSalaryPayments:      recentPayins,
	}, nil
}

func (s *AdminService) ListUsers(ctx context.Context, search, kycStatus, accountStatus string, page, size int) (AdminUsersPageResponse, error) {
	if page < 0 {
		page = 0
	}
	if size < 1 {
		size = 10
	}
	if size > 50 {
		size = 50
	}
	users, total, err := s.userRepo.ListCustomers(ctx, search, kycStatus, accountStatus, page, size)
	if err != nil {
		return AdminUsersPageResponse{}, problem.Internal(err)
	}
	totalPages := int((total + int64(size) - 1) / int64(size))
	return AdminUsersPageResponse{
		Items:      s.toCustomerSummaries(ctx, users),
		Page:       page,
		Size:       size,
		TotalItems: total,
		TotalPages: totalPages,
	}, nil
}

func (s *AdminService) GetUserDetail(ctx context.Context, targetUserID uuid.UUID) (AdminUserDetailResponse, error) {
	u, err := s.userRepo.GetByID(ctx, nil, targetUserID)
	if err != nil || u.Role != domain.RoleCustomer {
		return AdminUserDetailResponse{}, problem.NotFound("USER_NOT_FOUND", "Customer not found.")
	}
	summary := s.toCustomerSummaries(ctx, []domain.User{u})[0]

	var latestKYCPtr *KYCSummaryView
	if kycRec, err := s.kycRepo.GetLatestByUserID(ctx, nil, targetUserID); err == nil {
		v := toKYCSummaryView(kycRec)
		latestKYCPtr = &v
	}

	var salSummary *SalaryAccountSummary
	if salRec, err := s.salaryRepo.GetByUserID(ctx, nil, targetUserID); err == nil {
		v := toSalaryAccountSummary(salRec, u.Timezone)
		salSummary = &v
	}

	var salBalance money.MinorUnits
	if salAcc, err := s.ledgerRepo.EnsureUserAccount(ctx, nil, targetUserID, domain.LedgerUserSalary, u.CurrencyCode); err == nil {
		salBalance, _ = s.ledgerRepo.GetAccountBalance(ctx, nil, salAcc.ID)
	}

	wallets, _ := s.destSvc.ListWallets(ctx, targetUserID)
	beneficiaries, _ := s.destSvc.ListBeneficiaries(ctx, targetUserID)
	splitOverview, _ := s.splitRule.GetOverview(ctx, targetUserID, "ALL", "")
	deposits, _ := s.splitRepo.ListDepositsByUser(ctx, targetUserID, 10)
	hist, _ := s.splitEng.ListHistory(ctx, targetUserID, "ALL", 0, 10)

	return AdminUserDetailResponse{
		User:             summary,
		LatestKYC:        latestKYCPtr,
		SalaryAccount:    salSummary,
		SalaryBalance:    salBalance,
		Wallets:          wallets,
		Beneficiaries:    beneficiaries,
		SplitRules:       splitOverview.Rules,
		RecentDeposits:   deposits,
		RecentExecutions: hist.Items,
	}, nil
}

func (s *AdminService) UpdateUserActiveStatus(ctx context.Context, adminID, targetUserID uuid.UUID, active bool, reason string, ip, ua *string) (AdminUserDetailResponse, error) {
	if len(strings.TrimSpace(reason)) > 300 {
		return AdminUserDetailResponse{}, problem.Validation("Validation failed", map[string]string{"reason": "Reason must be 300 characters or fewer."})
	}
	err := s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		u, err := s.userRepo.GetByID(ctx, tx, targetUserID)
		if err != nil || u.Role != domain.RoleCustomer {
			return problem.NotFound("USER_NOT_FOUND", "Customer not found.")
		}
		if _, err := s.userRepo.UpdateActiveStatus(ctx, tx, targetUserID, active); err != nil {
			return problem.Internal(err)
		}
		if !active {
			if err := s.tokRepo.RevokeAllUserRefreshTokens(ctx, tx, targetUserID); err != nil {
				return problem.Internal(err)
			}
		}
		action := "ADMIN_USER_REACTIVATED"
		if !active {
			action = "ADMIN_USER_SUSPENDED"
		}
		s.audit.Record(ctx, tx, &adminID, string(domain.RoleAdmin), action, "USER", targetUserID.String(), map[string]any{"reason": strings.TrimSpace(reason)}, ip, ua)
		return nil
	})
	if err != nil {
		return AdminUserDetailResponse{}, err
	}
	return s.GetUserDetail(ctx, targetUserID)
}

func (s *AdminService) ReviewUserKYC(ctx context.Context, adminID, targetUserID uuid.UUID, decision, reason string, ip, ua *string) (AdminUserDetailResponse, error) {
	dec := strings.ToUpper(strings.TrimSpace(decision))
	trimmedReason := strings.TrimSpace(reason)
	if dec != "APPROVE" && dec != "REJECT" {
		return AdminUserDetailResponse{}, problem.BadRequest("INVALID_KYC_DECISION", "Decision must be APPROVE or REJECT.")
	}
	if dec == "REJECT" && len(trimmedReason) < 5 {
		return AdminUserDetailResponse{}, problem.Validation("Validation failed", map[string]string{"reason": "Provide a rejection reason of at least 5 characters."})
	}
	if len(trimmedReason) > 500 {
		return AdminUserDetailResponse{}, problem.Validation("Validation failed", map[string]string{"reason": "Reason must be 500 characters or fewer."})
	}

	nextStatus := domain.KYCApproved
	if dec == "REJECT" {
		nextStatus = domain.KYCRejected
	}

	err := s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		u, err := s.userRepo.GetByID(ctx, tx, targetUserID)
		if err != nil || u.Role != domain.RoleCustomer {
			return problem.NotFound("USER_NOT_FOUND", "Customer not found.")
		}
		if _, err := s.userRepo.UpdateKYCStatus(ctx, tx, targetUserID, nextStatus); err != nil {
			return problem.Internal(err)
		}
		if latest, lErr := s.kycRepo.GetLatestByUserID(ctx, tx, targetUserID); lErr == nil {
			var rPtr *string
			if trimmedReason != "" {
				rPtr = &trimmedReason
			}
			if _, err := s.kycRepo.UpdateStatus(ctx, tx, latest.ID, nextStatus, rPtr); err != nil {
				return problem.Internal(err)
			}
		}
		s.audit.Record(ctx, tx, &adminID, string(domain.RoleAdmin), "ADMIN_KYC_"+dec, "USER", targetUserID.String(), map[string]any{"reason": trimmedReason}, ip, ua)
		return nil
	})
	if err != nil {
		return AdminUserDetailResponse{}, err
	}

	if nextStatus == domain.KYCApproved {
		_, _ = s.onboarding.ProvisionSalaryAccount(ctx, targetUserID)
		url := "/dashboard"
		s.notif.NotifyInApp(ctx, targetUserID, "KYC_APPROVED", "Identity verification approved",
			"Your identity has been verified and your dedicated salary account is active.", &url, nil)
	} else {
		url := "/onboarding/kyc"
		s.notif.NotifyInApp(ctx, targetUserID, "KYC_REJECTED", "Identity verification requires attention",
			"Your KYC verification was rejected: "+trimmedReason, &url, nil)
	}

	return s.GetUserDetail(ctx, targetUserID)
}

func (s *AdminService) ListTestPayIns(ctx context.Context, page, size int) (AdminTestPayInPageResponse, error) {
	if page < 0 {
		page = 0
	}
	if size < 1 {
		size = 10
	}
	if size > 50 {
		size = 50
	}
	rows, total, err := s.adminRepo.ListTestPayIns(ctx, page, size)
	if err != nil {
		return AdminTestPayInPageResponse{}, problem.Internal(err)
	}
	items := make([]AdminTestPayInView, 0, len(rows))
	for _, r := range rows {
		items = append(items, AdminTestPayInView{
			ID:                  r.ID,
			AdminUserID:         r.AdminUserID,
			TargetUserID:        r.TargetUserID,
			TargetCustomerName:  r.TargetCustomerName,
			TargetCustomerEmail: r.TargetCustomerEmail,
			SalaryAccountID:     r.SalaryAccountID,
			SalaryDepositID:     r.SalaryDepositID,
			SplitExecutionID:    r.SplitExecutionID,
			ProviderReference:   r.ProviderReference,
			SenderName:          r.SenderName,
			AmountMinor:         r.AmountMinor,
			CurrencyCode:        r.CurrencyCode,
			TriggerAutoSplit:    r.TriggerAutoSplit,
			Status:              r.Status,
			ExecutionStatus:     r.ExecutionStatus,
			Notes:               r.Notes,
			CreatedAt:           r.CreatedAt,
		})
	}
	totalPages := int((total + int64(size) - 1) / int64(size))
	return AdminTestPayInPageResponse{
		Items:      items,
		Page:       page,
		Size:       size,
		TotalItems: total,
		TotalPages: totalPages,
	}, nil
}

// SimulateSalaryPayIn commits the deposit + Phase A reservation in DB first, then dispatches Phase B outside any DB tx.
func (s *AdminService) SimulateSalaryPayIn(
	ctx context.Context,
	adminID, targetUserID uuid.UUID,
	idempotencyKey string,
	amountMinor money.MinorUnits,
	senderName string,
	triggerAutoSplit bool,
	notes *string,
	ip, ua *string,
) (AdminTestPayInView, error) {
	idemKey := strings.TrimSpace(idempotencyKey)
	if idemKey == "" || len(idemKey) > 128 {
		return AdminTestPayInView{}, problem.BadRequest("IDEMPOTENCY_KEY_REQUIRED", "Idempotency-Key header is required.")
	}
	if amountMinor < 100 || amountMinor > 50_000_000_00 {
		return AdminTestPayInView{}, problem.Validation("Validation failed", map[string]string{
			"amountMinor": "Amount must be between ₦1.00 and ₦500,000,000.00.",
		})
	}

	scopedKey := "admin-payin:" + idemKey
	if existing, err := s.adminRepo.GetTestPayInByIdempotencyKey(ctx, nil, scopedKey); err == nil {
		return AdminTestPayInView{
			ID:                  existing.ID,
			AdminUserID:         existing.AdminUserID,
			TargetUserID:        existing.TargetUserID,
			TargetCustomerName:  existing.TargetCustomerName,
			TargetCustomerEmail: existing.TargetCustomerEmail,
			SalaryAccountID:     existing.SalaryAccountID,
			SalaryDepositID:     existing.SalaryDepositID,
			SplitExecutionID:    existing.SplitExecutionID,
			ProviderReference:   existing.ProviderReference,
			SenderName:          existing.SenderName,
			AmountMinor:         existing.AmountMinor,
			CurrencyCode:        existing.CurrencyCode,
			TriggerAutoSplit:    existing.TriggerAutoSplit,
			Status:              existing.Status,
			ExecutionStatus:     existing.ExecutionStatus,
			Notes:               existing.Notes,
			CreatedAt:           existing.CreatedAt,
		}, nil
	}

	sender := strings.TrimSpace(senderName)
	if sender == "" {
		sender = "Admin Test Payroll"
	}

	var payinID uuid.UUID
	var deposit domain.SalaryDeposit
	var customer domain.User
	err := s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		u, err := s.userRepo.GetByID(ctx, tx, targetUserID)
		if err != nil || u.Role != domain.RoleCustomer {
			return problem.NotFound("USER_NOT_FOUND", "Target customer not found.")
		}
		if u.KYCStatus != domain.KYCApproved || !u.Active {
			return problem.Unprocessable("USER_NOT_ELIGIBLE_FOR_PAYIN", "Target customer must be active and KYC approved.")
		}
		salAcct, err := s.salaryRepo.GetByUserID(ctx, tx, targetUserID)
		if err != nil || salAcct.Status != domain.SalaryAccountActive {
			return problem.Unprocessable("SALARY_ACCOUNT_NOT_ACTIVE", "Target customer does not have an active salary collection account.")
		}

		provRef := "ADMIN-PAYIN-" + uuid.NewString()[:12]
		dep, _, err := s.splitEng.RecordIncomingSalaryInTx(ctx, tx, salAcct, provRef, sender, amountMinor, time.Now().UTC())
		if err != nil {
			return err
		}

		rec, err := s.adminRepo.CreateTestPayIn(ctx, tx, domain.AdminTestPayIn{
			AdminUserID:       adminID,
			TargetUserID:      targetUserID,
			SalaryAccountID:   salAcct.ID,
			SalaryDepositID:   dep.ID,
			IdempotencyKey:    scopedKey,
			ProviderReference: provRef,
			SenderName:        sender,
			AmountMinor:       amountMinor,
			CurrencyCode:      salAcct.CurrencyCode,
			TriggerAutoSplit:  triggerAutoSplit,
			Status:            "CONFIRMED",
			Notes:             notes,
		})
		if err != nil {
			return problem.Internal(err)
		}
		payinID = rec.ID
		deposit = dep
		customer = u
		s.audit.Record(ctx, tx, &adminID, string(domain.RoleAdmin), "ADMIN_TEST_PAYIN_CREATED", "ADMIN_PAYIN", rec.ID.String(), map[string]any{"targetUserId": targetUserID.String(), "amountMinor": int64(amountMinor)}, ip, ua)
		return nil
	})
	if err != nil {
		return AdminTestPayInView{}, err
	}

	s.notif.NotifySalaryReceived(ctx, customer.ID, deposit.AmountMinor, deposit.SenderName)

	if triggerAutoSplit {
		exec, transfers, existed, splitErr := s.splitEng.ExecutePhaseAForDeposit(ctx, customer.ID, deposit.ID)
		if splitErr == nil {
			execID := exec.ID
			_ = s.adminRepo.UpdateTestPayInOutcome(ctx, nil, payinID, &execID, "SPLIT_TRIGGERED")
			if !existed {
				s.splitEng.DispatchPhaseBOutsideTx(ctx, exec, transfers)
			}
		} else {
			_ = s.adminRepo.UpdateTestPayInOutcome(ctx, nil, payinID, nil, "CONFIRMED_NO_SPLIT")
		}
	}

	row, err := s.adminRepo.GetTestPayInByIdempotencyKey(ctx, nil, scopedKey)
	if err != nil {
		return AdminTestPayInView{}, problem.Internal(err)
	}
	return AdminTestPayInView{
		ID:                  row.ID,
		AdminUserID:         row.AdminUserID,
		TargetUserID:        row.TargetUserID,
		TargetCustomerName:  row.TargetCustomerName,
		TargetCustomerEmail: row.TargetCustomerEmail,
		SalaryAccountID:     row.SalaryAccountID,
		SalaryDepositID:     row.SalaryDepositID,
		SplitExecutionID:    row.SplitExecutionID,
		ProviderReference:   row.ProviderReference,
		SenderName:          row.SenderName,
		AmountMinor:         row.AmountMinor,
		CurrencyCode:        row.CurrencyCode,
		TriggerAutoSplit:    row.TriggerAutoSplit,
		Status:              row.Status,
		ExecutionStatus:     row.ExecutionStatus,
		Notes:               row.Notes,
		CreatedAt:           row.CreatedAt,
	}, nil
}

func (s *AdminService) ListGlobalTransactions(ctx context.Context, txType, status, search string, page, size int) (AdminTransactionsPageResponse, error) {
	if page < 0 {
		page = 0
	}
	if size < 1 {
		size = 15
	}
	if size > 50 {
		size = 50
	}
	rows, total, err := s.adminRepo.ListGlobalTransactions(ctx, txType, status, search, page, size)
	if err != nil {
		return AdminTransactionsPageResponse{}, problem.Internal(err)
	}
	items := make([]AdminGlobalTransactionView, 0, len(rows))
	for _, r := range rows {
		st := "COMPLETED"
		if r.TransferStatus != nil {
			st = string(*r.TransferStatus)
			if *r.TransferStatus == domain.TransferSuccess {
				st = "COMPLETED"
			}
		} else if r.TransactionType == domain.TxSplitPayoutReverse {
			st = "REVERSED"
		}
		items = append(items, AdminGlobalTransactionView{
			ID:              r.ID,
			ReferenceCode:   r.ReferenceCode,
			TransactionType: r.TransactionType,
			Description:     r.Description,
			AmountMinor:     r.AmountMinor,
			CurrencyCode:    r.CurrencyCode,
			CustomerID:      r.CustomerID,
			CustomerEmail:   r.CustomerEmail,
			CustomerName:    r.CustomerName,
			Status:          st,
			CreatedAt:       r.CreatedAt,
		})
	}
	totalPages := int((total + int64(size) - 1) / int64(size))
	return AdminTransactionsPageResponse{
		Items:      items,
		Page:       page,
		Size:       size,
		TotalItems: total,
		TotalPages: totalPages,
	}, nil
}

func (s *AdminService) ListAuditLogs(ctx context.Context, search string, page, size int) (AdminAuditLogPageResponse, error) {
	if page < 0 {
		page = 0
	}
	if size < 1 {
		size = 15
	}
	if size > 50 {
		size = 50
	}
	items, total, err := s.auditRepo.List(ctx, search, page, size)
	if err != nil {
		return AdminAuditLogPageResponse{}, problem.Internal(err)
	}
	totalPages := int((total + int64(size) - 1) / int64(size))
	return AdminAuditLogPageResponse{
		Items:      items,
		Page:       page,
		Size:       size,
		TotalItems: total,
		TotalPages: totalPages,
	}, nil
}

func (s *AdminService) GetSystemStatus(ctx context.Context) (AdminSystemStatusResponse, error) {
	stats, err := s.adminRepo.GetPlatformStats(ctx)
	if err != nil {
		return AdminSystemStatusResponse{}, problem.Internal(err)
	}
	webhooks, err := s.adminRepo.ListRecentWebhooks(ctx, 10)
	if err != nil {
		return AdminSystemStatusResponse{}, problem.Internal(err)
	}
	return AdminSystemStatusResponse{
		PaystackConfigured:    s.payment.IsConfigured(),
		DojahConfigured:       s.kyc.IsConfigured("NG"),
		EmailProvider:         s.email.ProviderName(),
		EmailConfigured:       s.email.IsConfigured(),
		DefaultCurrency:       money.DefaultCurrency,
		DefaultTimezone:       "Africa/Lagos",
		TotalWebhooksCount:    stats.TotalWebhooksCount,
		FailedWebhooksCount:   stats.FailedWebhooksCount,
		PendingTransfersCount: stats.PendingTransfersCount,
		FailedTransfersCount:  stats.FailedTransfersCount,
		RecentWebhooks:        webhooks,
	}, nil
}
