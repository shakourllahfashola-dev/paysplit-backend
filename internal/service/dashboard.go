package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/repository/postgres"
)

type DashboardService struct {
	userRepo   *postgres.UserRepository
	salaryRepo *postgres.SalaryAccountRepository
	ledgerRepo *postgres.LedgerRepository
	destSvc    *DestinationService
	splitRepo  *postgres.SplitRepository
	splitRule  *SplitRuleService
	txRepo     *postgres.LedgerRepository
	notifRepo  *postgres.NotificationRepository
}

func NewDashboardService(
	userRepo *postgres.UserRepository,
	salaryRepo *postgres.SalaryAccountRepository,
	ledgerRepo *postgres.LedgerRepository,
	destSvc *DestinationService,
	splitRepo *postgres.SplitRepository,
	splitRule *SplitRuleService,
	notifRepo *postgres.NotificationRepository,
) *DashboardService {
	return &DashboardService{
		userRepo:   userRepo,
		salaryRepo: salaryRepo,
		ledgerRepo: ledgerRepo,
		destSvc:    destSvc,
		splitRepo:  splitRepo,
		splitRule:  splitRule,
		txRepo:     ledgerRepo,
		notifRepo:  notifRepo,
	}
}

type CashFlowPointView struct {
	Month                   string           `json:"month"`
	WalletAllocationsMinor  money.MinorUnits `json:"walletAllocationsMinor"`
	BeneficiaryPayoutsMinor money.MinorUnits `json:"beneficiaryPayoutsMinor"`
	SalaryReceivedMinor     money.MinorUnits `json:"salaryReceivedMinor"`
}

type DashboardSummaryResponse struct {
	KYCStatus                      domain.KYCStatus          `json:"kycStatus"`
	SalaryAccount                  *SalaryAccountSummary     `json:"salaryAccount"`
	SalaryBalanceMinor             money.MinorUnits          `json:"salaryBalanceMinor"`
	SplittableAvailableMinor       money.MinorUnits          `json:"splittableAvailableMinor"`
	ReturnedWalletFundsExcluded    money.MinorUnits          `json:"returnedWalletFundsExcludedMinor"`
	TotalWalletBalanceMinor        money.MinorUnits          `json:"totalWalletBalanceMinor"`
	PendingPayoutMinor             money.MinorUnits          `json:"pendingPayoutMinor"`
	LatestConfirmedSalaryMinor     money.MinorUnits          `json:"latestConfirmedSalaryMinor"`
	ProjectedAllocatedMinor        money.MinorUnits          `json:"projectedAllocatedMinor"`
	ProjectedRemainderMinor        money.MinorUnits          `json:"projectedRemainderMinor"`
	FundStatus                     string                    `json:"fundStatus"`
	SalaryExpectedButNotReceived   bool                      `json:"salaryExpectedButNotReceived"`
	MonthOverMonthChangePercent    *float64                  `json:"monthOverMonthChangePercent"`
	CurrencyCode                   string                    `json:"currencyCode"`
	MonthlyCashFlow                []CashFlowPointView       `json:"monthlyCashFlow"`
	TopWallets                     []WalletSummaryView       `json:"topWallets"`
	RecentTransactions             []TransactionSummaryView  `json:"recentTransactions"`
	UnreadNotificationCount        int64                     `json:"unreadNotificationCount"`
	RecentNotifications            []domain.Notification     `json:"recentNotifications"`
}

func (s *DashboardService) GetSummary(ctx context.Context, userID uuid.UUID, months int) (DashboardSummaryResponse, error) {
	if months < 3 {
		months = 6
	}
	if months > 12 {
		months = 12
	}

	user, err := s.userRepo.GetByID(ctx, nil, userID)
	if err != nil {
		return DashboardSummaryResponse{}, problem.NotFound("USER_NOT_FOUND", "User not found.")
	}

	var salSummary *SalaryAccountSummary
	var salRec *domain.SalaryAccount
	if rec, err := s.salaryRepo.GetByUserID(ctx, nil, userID); err == nil {
		salRec = &rec
		v := toSalaryAccountSummary(rec, user.Timezone)
		salSummary = &v
	}

	var salaryBalance, pendingBalance money.MinorUnits
	if salAcc, err := s.ledgerRepo.EnsureUserAccount(ctx, nil, userID, domain.LedgerUserSalary, user.CurrencyCode); err == nil {
		salaryBalance, _ = s.ledgerRepo.GetAccountBalance(ctx, nil, salAcc.ID)
	}
	if pendAcc, err := s.ledgerRepo.EnsureUserAccount(ctx, nil, userID, domain.LedgerUserPendingPayout, user.CurrencyCode); err == nil {
		pendingBalance, _ = s.ledgerRepo.GetAccountBalance(ctx, nil, pendAcc.ID)
	}

	unallocatedSum, _ := s.splitRepo.SumUnallocatedForUser(ctx, nil, userID)
	splittable := unallocatedSum
	if salaryBalance < splittable {
		splittable = salaryBalance
	}
	excluded := salaryBalance - splittable
	if excluded < 0 {
		excluded = 0
	}

	wallets, _ := s.destSvc.ListWallets(ctx, userID)
	var totalWallets money.MinorUnits
	for _, w := range wallets {
		totalWallets += w.BalanceMinor
	}
	topWallets := wallets
	if len(topWallets) > 5 {
		topWallets = topWallets[:5]
	}

	var latestConfirmed money.MinorUnits
	var latestDepositPtr *domain.SalaryDeposit
	if dep, err := s.splitRepo.GetLatestDeposit(ctx, nil, userID); err == nil {
		latestDepositPtr = &dep
		latestConfirmed = dep.AmountMinor
	}

	expectedNotReceived := false
	if salRec != nil && salRec.ExpectedSalaryDay != nil {
		loc, err := time.LoadLocation(user.Timezone)
		if err != nil {
			loc = time.UTC
		}
		nowLocal := time.Now().In(loc)
		todayLocal := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
		thisMonthPayday := clampedDayOfMonth(nowLocal.Year(), nowLocal.Month(), int(*salRec.ExpectedSalaryDay), loc)
		monthStart := time.Date(nowLocal.Year(), nowLocal.Month(), 1, 0, 0, 0, 0, loc)
		if todayLocal.After(thisMonthPayday) {
			if latestDepositPtr == nil || latestDepositPtr.ReceivedAt.In(loc).Before(monthStart) {
				expectedNotReceived = true
			}
		}
	}

	overview, _ := s.splitRule.GetOverview(ctx, userID, "ALL", "")
	fundStatus := "UNAVAILABLE"
	if splittable > 0 {
		fundStatus = "AVAILABLE"
	}

	nowUTC := time.Now().UTC()
	startMonth := time.Date(nowUTC.Year(), nowUTC.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -(months - 1), 0)
	points, _ := s.ledgerRepo.GetMonthlyCashFlow(ctx, userID, startMonth)
	pointMap := make(map[string]postgres.MonthlyCashFlowPoint, len(points))
	for _, p := range points {
		pointMap[p.MonthKey] = p
	}

	cashFlow := make([]CashFlowPointView, 0, months)
	for i := 0; i < months; i++ {
		m := startMonth.AddDate(0, i, 0)
		key := m.Format("2006-01")
		p := pointMap[key]
		cashFlow = append(cashFlow, CashFlowPointView{
			Month:                   key,
			WalletAllocationsMinor:  p.WalletInflow,
			BeneficiaryPayoutsMinor: p.BeneficiaryOut,
			SalaryReceivedMinor:     p.SalaryInflow,
		})
	}

	var momChange *float64
	if len(cashFlow) >= 2 {
		prev := cashFlow[len(cashFlow)-2].SalaryReceivedMinor
		curr := cashFlow[len(cashFlow)-1].SalaryReceivedMinor
		if prev > 0 {
			pct := float64(curr-prev) * 100.0 / float64(prev)
			momChange = &pct
		}
	}

	txRows, _, _, _ := s.txRepo.ListUserTransactions(ctx, userID, postgres.TransactionFilter{}, 0, 6)
	recentTx := make([]TransactionSummaryView, 0, len(txRows))
	for _, r := range txRows {
		recentTx = append(recentTx, toTransactionSummaryView(r))
	}

	notifs, unread, _ := s.notifRepo.ListRecentByUser(ctx, userID, 5)

	return DashboardSummaryResponse{
		KYCStatus:                    user.KYCStatus,
		SalaryAccount:                salSummary,
		SalaryBalanceMinor:           salaryBalance,
		SplittableAvailableMinor:     splittable,
		ReturnedWalletFundsExcluded:  excluded,
		TotalWalletBalanceMinor:      totalWallets,
		PendingPayoutMinor:           pendingBalance,
		LatestConfirmedSalaryMinor:   latestConfirmed,
		ProjectedAllocatedMinor:      overview.ProjectedAllocatedMinor,
		ProjectedRemainderMinor:      overview.ProjectedRemainderMinor,
		FundStatus:                   fundStatus,
		SalaryExpectedButNotReceived: expectedNotReceived,
		MonthOverMonthChangePercent:  momChange,
		CurrencyCode:                 user.CurrencyCode,
		MonthlyCashFlow:              cashFlow,
		TopWallets:                   topWallets,
		RecentTransactions:           recentTx,
		UnreadNotificationCount:      unread,
		RecentNotifications:          notifs,
	}, nil
}
