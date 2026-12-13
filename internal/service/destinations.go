package service

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/cache"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/db"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/security"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/repository/postgres"
)

var (
	hexColorRegex = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	nubanRegex    = regexp.MustCompile(`^\d{10}$`)
)

type DestinationService struct {
	txMgr       *db.TxManager
	destRepo    *postgres.DestinationRepository
	ledgerRepo  *postgres.LedgerRepository
	splitRepo   *postgres.SplitRepository
	ledgerSvc   *LedgerService
	payment     domain.PaymentGateway
	audit       *AuditService
	banksCache  *cache.TTLCache[string, []domain.BankInfo]
	nubanCache  *cache.TTLCache[string, domain.ResolvedBankAccount]
}

func NewDestinationService(
	txMgr *db.TxManager,
	destRepo *postgres.DestinationRepository,
	ledgerRepo *postgres.LedgerRepository,
	splitRepo *postgres.SplitRepository,
	ledgerSvc *LedgerService,
	payment domain.PaymentGateway,
	audit *AuditService,
) *DestinationService {
	return &DestinationService{
		txMgr:      txMgr,
		destRepo:   destRepo,
		ledgerRepo: ledgerRepo,
		splitRepo:  splitRepo,
		ledgerSvc:  ledgerSvc,
		payment:    payment,
		audit:      audit,
		banksCache: cache.NewTTLCache[string, []domain.BankInfo](time.Hour),
		nubanCache: cache.NewTTLCache[string, domain.ResolvedBankAccount](time.Hour),
	}
}

type WalletSummaryView struct {
	ID                uuid.UUID             `json:"id"`
	Name              string                `json:"name"`
	Category          domain.WalletCategory `json:"category"`
	Description       *string               `json:"description"`
	AccentColor       string                `json:"accentColor"`
	TargetAmountMinor *money.MinorUnits     `json:"targetAmountMinor"`
	BalanceMinor      money.MinorUnits      `json:"balanceMinor"`
	CurrencyCode      string                `json:"currencyCode"`
	ProgressPercent   *int                  `json:"progressPercent"`
	CreatedAt         time.Time             `json:"createdAt"`
}

type WalletDetailView struct {
	WalletSummaryView
	LedgerAccountID     uuid.UUID        `json:"ledgerAccountId"`
	TotalAllocatedMinor money.MinorUnits `json:"totalAllocatedMinor"`
	TotalMovedBackMinor money.MinorUnits `json:"totalMovedBackMinor"`
}

type WalletActivityItemView struct {
	TransactionID   uuid.UUID                    `json:"transactionId"`
	ReferenceCode   string                       `json:"referenceCode"`
	TransactionType domain.LedgerTransactionType `json:"transactionType"`
	Direction       domain.LedgerDirection       `json:"direction"`
	Description     string                       `json:"description"`
	WalletID        *uuid.UUID                   `json:"walletId"`
	WalletName      string                       `json:"walletName"`
	AmountMinor     money.MinorUnits             `json:"amountMinor"`
	CurrencyCode    string                       `json:"currencyCode"`
	CreatedAt       time.Time                    `json:"createdAt"`
}

type WalletActivityPageResponse struct {
	Items      []WalletActivityItemView `json:"items"`
	Page       int                      `json:"page"`
	Size       int                      `json:"size"`
	TotalItems int64                    `json:"totalItems"`
	TotalPages int                      `json:"totalPages"`
}

type MoveToSalaryResponse struct {
	TransactionID      uuid.UUID        `json:"transactionId"`
	ReferenceCode      string           `json:"referenceCode"`
	WalletID           uuid.UUID        `json:"walletId"`
	AmountMinor        money.MinorUnits `json:"amountMinor"`
	WalletBalanceMinor money.MinorUnits `json:"walletBalanceMinor"`
	SalaryBalanceMinor money.MinorUnits `json:"salaryBalanceMinor"`
	CreatedAt          time.Time        `json:"createdAt"`
}

type BeneficiaryView struct {
	ID                  uuid.UUID                `json:"id"`
	Name                string                   `json:"name"`
	BankCode            string                   `json:"bankCode"`
	BankName            string                   `json:"bankName"`
	AccountNumber       *string                  `json:"accountNumber"`
	MaskedAccountNumber string                   `json:"maskedAccountNumber"`
	AccountName         string                   `json:"accountName"`
	Category            string                   `json:"category"`
	Narration           *string                  `json:"narration"`
	Status              domain.BeneficiaryStatus `json:"status"`
	TotalAllocatedMinor *money.MinorUnits        `json:"totalAllocatedMinor,omitempty"`
	CreatedAt           time.Time                `json:"createdAt"`
}

func computeWalletProgress(bal money.MinorUnits, target *money.MinorUnits) *int {
	if target == nil || *target <= 0 {
		return nil
	}
	if bal <= 0 {
		z := 0
		return &z
	}
	pct := int((int64(bal) * 100) / int64(*target))
	if pct > 100 {
		pct = 100
	}
	return &pct
}

func (s *DestinationService) ListWallets(ctx context.Context, userID uuid.UUID) ([]WalletSummaryView, error) {
	wallets, err := s.destRepo.ListActiveWalletsByUser(ctx, nil, userID)
	if err != nil {
		return nil, problem.Internal(err)
	}
	acctIDs := make([]uuid.UUID, 0, len(wallets))
	for _, w := range wallets {
		acctIDs = append(acctIDs, w.LedgerAccountID)
	}
	bals, err := s.ledgerRepo.GetBalancesByAccountIDs(ctx, nil, acctIDs)
	if err != nil {
		return nil, problem.Internal(err)
	}
	out := make([]WalletSummaryView, 0, len(wallets))
	for _, w := range wallets {
		bal := bals[w.LedgerAccountID]
		out = append(out, WalletSummaryView{
			ID:                w.ID,
			Name:              w.Name,
			Category:          w.Category,
			Description:       w.Description,
			AccentColor:       w.AccentColor,
			TargetAmountMinor: w.TargetAmountMinor,
			BalanceMinor:      bal,
			CurrencyCode:      money.DefaultCurrency,
			ProgressPercent:   computeWalletProgress(bal, w.TargetAmountMinor),
			CreatedAt:         w.CreatedAt,
		})
	}
	return out, nil
}

func (s *DestinationService) CreateWallet(ctx context.Context, userID uuid.UUID, name string, category domain.WalletCategory, description *string, accentColor string, targetMinor *money.MinorUnits, ip, ua *string) (WalletSummaryView, error) {
	trimmedName := strings.TrimSpace(name)
	color := strings.TrimSpace(accentColor)
	if color == "" {
		color = "#2689D4"
	}
	fields := map[string]string{}
	if len(trimmedName) < 1 || len(trimmedName) > 80 {
		fields["name"] = "Wallet name must be 1-80 characters."
	}
	if !domain.ValidWalletCategory(string(category)) {
		fields["category"] = "Select a valid wallet category."
	}
	if !hexColorRegex.MatchString(color) {
		fields["accentColor"] = "Accent color must be a 6-digit hex code."
	}
	if targetMinor != nil && *targetMinor <= 0 {
		fields["targetAmountMinor"] = "Target amount must be greater than zero."
	}
	var descPtr *string
	if description != nil && strings.TrimSpace(*description) != "" {
		d := strings.TrimSpace(*description)
		if len(d) > 240 {
			fields["description"] = "Description must be 240 characters or fewer."
		} else {
			descPtr = &d
		}
	}
	if len(fields) > 0 {
		return WalletSummaryView{}, problem.Validation("Validation failed", fields)
	}

	var created domain.Wallet
	err := s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		walletID := uuid.New()
		la, err := s.ledgerRepo.CreateWalletLedgerAccount(ctx, tx, userID, walletID, money.DefaultCurrency)
		if err != nil {
			return problem.Internal(err)
		}
		w, err := s.destRepo.CreateWallet(ctx, tx, domain.Wallet{
			ID:                walletID,
			UserID:            userID,
			Name:              trimmedName,
			Category:          category,
			Description:       descPtr,
			AccentColor:       color,
			TargetAmountMinor: targetMinor,
			LedgerAccountID:   la.ID,
		})
		if err != nil {
			if errors.Is(err, postgres.ErrWalletNameExists) {
				return problem.Conflict("WALLET_NAME_EXISTS", "A wallet with that name already exists.")
			}
			return problem.Internal(err)
		}
		created = w
		s.audit.Record(ctx, tx, &userID, string(domain.RoleCustomer), "WALLET_CREATED", "WALLET", w.ID.String(), map[string]any{"name": w.Name}, ip, ua)
		return nil
	})
	if err != nil {
		return WalletSummaryView{}, err
	}

	return WalletSummaryView{
		ID:                created.ID,
		Name:              created.Name,
		Category:          created.Category,
		Description:       created.Description,
		AccentColor:       created.AccentColor,
		TargetAmountMinor: created.TargetAmountMinor,
		BalanceMinor:      0,
		CurrencyCode:      money.DefaultCurrency,
		ProgressPercent:   computeWalletProgress(0, created.TargetAmountMinor),
		CreatedAt:         created.CreatedAt,
	}, nil
}

func (s *DestinationService) GetWalletDetail(ctx context.Context, userID, walletID uuid.UUID) (WalletDetailView, error) {
	w, err := s.destRepo.GetWalletByIDForUser(ctx, nil, userID, walletID)
	if err != nil || w.Archived {
		return WalletDetailView{}, problem.NotFound("WALLET_NOT_FOUND", "Wallet not found.")
	}
	bal, err := s.ledgerRepo.GetAccountBalance(ctx, nil, w.LedgerAccountID)
	if err != nil {
		return WalletDetailView{}, problem.Internal(err)
	}
	allocated, movedBack, err := s.destRepo.GetWalletFlows(ctx, w.LedgerAccountID)
	if err != nil {
		return WalletDetailView{}, problem.Internal(err)
	}
	return WalletDetailView{
		WalletSummaryView: WalletSummaryView{
			ID:                w.ID,
			Name:              w.Name,
			Category:          w.Category,
			Description:       w.Description,
			AccentColor:       w.AccentColor,
			TargetAmountMinor: w.TargetAmountMinor,
			BalanceMinor:      bal,
			CurrencyCode:      money.DefaultCurrency,
			ProgressPercent:   computeWalletProgress(bal, w.TargetAmountMinor),
			CreatedAt:         w.CreatedAt,
		},
		LedgerAccountID:     w.LedgerAccountID,
		TotalAllocatedMinor: allocated,
		TotalMovedBackMinor: movedBack,
	}, nil
}

func (s *DestinationService) UpdateWallet(ctx context.Context, userID, walletID uuid.UUID, name string, category domain.WalletCategory, description *string, accentColor string, targetMinor *money.MinorUnits, ip, ua *string) (WalletDetailView, error) {
	trimmedName := strings.TrimSpace(name)
	color := strings.TrimSpace(accentColor)
	if color == "" {
		color = "#2689D4"
	}
	fields := map[string]string{}
	if len(trimmedName) < 1 || len(trimmedName) > 80 {
		fields["name"] = "Wallet name must be 1-80 characters."
	}
	if !domain.ValidWalletCategory(string(category)) {
		fields["category"] = "Select a valid wallet category."
	}
	if !hexColorRegex.MatchString(color) {
		fields["accentColor"] = "Accent color must be a 6-digit hex code."
	}
	if targetMinor != nil && *targetMinor <= 0 {
		fields["targetAmountMinor"] = "Target amount must be greater than zero."
	}
	var descPtr *string
	if description != nil && strings.TrimSpace(*description) != "" {
		d := strings.TrimSpace(*description)
		descPtr = &d
	}
	if len(fields) > 0 {
		return WalletDetailView{}, problem.Validation("Validation failed", fields)
	}

	if _, err := s.destRepo.UpdateWallet(ctx, nil, userID, walletID, trimmedName, category, descPtr, color, targetMinor); err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return WalletDetailView{}, problem.NotFound("WALLET_NOT_FOUND", "Wallet not found.")
		}
		if errors.Is(err, postgres.ErrWalletNameExists) {
			return WalletDetailView{}, problem.Conflict("WALLET_NAME_EXISTS", "A wallet with that name already exists.")
		}
		return WalletDetailView{}, problem.Internal(err)
	}
	s.audit.Record(ctx, nil, &userID, string(domain.RoleCustomer), "WALLET_UPDATED", "WALLET", walletID.String(), map[string]any{"name": trimmedName}, ip, ua)
	return s.GetWalletDetail(ctx, userID, walletID)
}

func (s *DestinationService) ArchiveWallet(ctx context.Context, userID, walletID uuid.UUID, ip, ua *string) error {
	return s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		w, err := s.destRepo.GetWalletByIDForUser(ctx, tx, userID, walletID)
		if err != nil || w.Archived {
			return problem.NotFound("WALLET_NOT_FOUND", "Wallet not found.")
		}
		if _, err := s.ledgerRepo.LockAccountsForUpdate(ctx, tx, []uuid.UUID{w.LedgerAccountID}); err != nil {
			return problem.Internal(err)
		}
		bal, err := s.ledgerRepo.GetAccountBalance(ctx, tx, w.LedgerAccountID)
		if err != nil {
			return problem.Internal(err)
		}
		if bal > 0 {
			return problem.Conflict("WALLET_NON_ZERO_BALANCE", "Move remaining wallet funds back to your salary account before deleting this wallet.")
		}
		if err := s.destRepo.ArchiveWallet(ctx, tx, userID, walletID); err != nil {
			return problem.Internal(err)
		}
		if rule, err := s.splitRepo.GetRuleByDestination(ctx, tx, userID, domain.DestWallet, walletID); err == nil {
			_ = s.splitRepo.SoftDeleteRule(ctx, tx, userID, rule.ID)
		}
		s.audit.Record(ctx, tx, &userID, string(domain.RoleCustomer), "WALLET_ARCHIVED", "WALLET", walletID.String(), nil, ip, ua)
		return nil
	})
}

func (s *DestinationService) ListWalletActivity(ctx context.Context, userID uuid.UUID, walletID *uuid.UUID, direction, search string, page, size int) (WalletActivityPageResponse, error) {
	if page < 0 {
		page = 0
	}
	if size < 1 {
		size = 10
	}
	if size > 50 {
		size = 50
	}
	rows, total, err := s.ledgerRepo.ListWalletActivity(ctx, userID, walletID, direction, search, page, size)
	if err != nil {
		return WalletActivityPageResponse{}, problem.Internal(err)
	}
	items := make([]WalletActivityItemView, 0, len(rows))
	for _, r := range rows {
		items = append(items, WalletActivityItemView{
			TransactionID:   r.TransactionID,
			ReferenceCode:   r.ReferenceCode,
			TransactionType: r.TransactionType,
			Direction:       r.Direction,
			Description:     r.Description,
			WalletID:        r.WalletID,
			WalletName:      r.WalletName,
			AmountMinor:     r.AmountMinor,
			CurrencyCode:    r.CurrencyCode,
			CreatedAt:       r.CreatedAt,
		})
	}
	totalPages := int((total + int64(size) - 1) / int64(size))
	return WalletActivityPageResponse{
		Items:      items,
		Page:       page,
		Size:       size,
		TotalItems: total,
		TotalPages: totalPages,
	}, nil
}

// MoveToSalary moves funds internally from a wallet back to USER_SALARY without touching salary_deposits.unallocated_amount_minor.
func (s *DestinationService) MoveToSalary(ctx context.Context, userID, walletID uuid.UUID, amountMinor money.MinorUnits, idempotencyKey, description string, ip, ua *string) (MoveToSalaryResponse, error) {
	idemKey := strings.TrimSpace(idempotencyKey)
	if amountMinor <= 0 {
		return MoveToSalaryResponse{}, problem.Validation("Validation failed", map[string]string{
			"amountMinor": "Amount must be greater than zero.",
		})
	}
	if idemKey == "" || len(idemKey) > 128 {
		return MoveToSalaryResponse{}, problem.BadRequest("IDEMPOTENCY_KEY_REQUIRED", "A valid idempotencyKey is required.")
	}

	desc := strings.TrimSpace(description)
	var resp MoveToSalaryResponse
	err := s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		w, err := s.destRepo.GetWalletByIDForUser(ctx, tx, userID, walletID)
		if err != nil || w.Archived {
			return problem.NotFound("WALLET_NOT_FOUND", "Wallet not found.")
		}
		salAcc, err := s.ledgerRepo.EnsureUserAccount(ctx, tx, userID, domain.LedgerUserSalary, money.DefaultCurrency)
		if err != nil {
			return problem.Internal(err)
		}
		if desc == "" {
			desc = "Moved from " + w.Name + " wallet to salary balance"
		}
		scopedKey := "move-to-salary:" + userID.String() + ":" + walletID.String() + ":" + idemKey
		lt, err := s.ledgerSvc.PostBalancedInTx(ctx, tx, PostTransactionRequest{
			IdempotencyKey:  scopedKey,
			TransactionType: domain.TxWalletMoveToSalary,
			Description:     desc,
			CurrencyCode:    money.DefaultCurrency,
			Metadata: map[string]any{
				"walletId":   w.ID.String(),
				"walletName": w.Name,
			},
			Postings: []LedgerPosting{
				{AccountID: w.LedgerAccountID, Direction: domain.DirectionDebit, Amount: amountMinor},
				{AccountID: salAcc.ID, Direction: domain.DirectionCredit, Amount: amountMinor},
			},
		})
		if err != nil {
			return err
		}

		walBal, err := s.ledgerRepo.GetAccountBalance(ctx, tx, w.LedgerAccountID)
		if err != nil {
			return problem.Internal(err)
		}
		salBal, err := s.ledgerRepo.GetAccountBalance(ctx, tx, salAcc.ID)
		if err != nil {
			return problem.Internal(err)
		}
		s.audit.Record(ctx, tx, &userID, string(domain.RoleCustomer), "WALLET_MOVED_TO_SALARY", "WALLET", w.ID.String(), map[string]any{"amountMinor": int64(amountMinor)}, ip, ua)
		resp = MoveToSalaryResponse{
			TransactionID:      lt.ID,
			ReferenceCode:      lt.ReferenceCode,
			WalletID:           w.ID,
			AmountMinor:        amountMinor,
			WalletBalanceMinor: walBal,
			SalaryBalanceMinor: salBal,
			CreatedAt:          lt.CreatedAt,
		}
		return nil
	})
	return resp, err
}

func (s *DestinationService) ListBanks(ctx context.Context, country string) ([]domain.BankInfo, error) {
	c := strings.ToUpper(strings.TrimSpace(country))
	if c == "" {
		c = "NG"
	}
	if cached, ok := s.banksCache.Get("banks:" + c); ok {
		return cached, nil
	}
	banks, err := s.payment.ListBanks(ctx, c)
	if err != nil {
		return nil, err
	}
	s.banksCache.Set("banks:"+c, banks)
	return banks, nil
}

func (s *DestinationService) ResolveBankAccount(ctx context.Context, bankCode, accountNumber string) (domain.ResolvedBankAccount, error) {
	code := strings.TrimSpace(bankCode)
	acct := strings.TrimSpace(accountNumber)
	fields := map[string]string{}
	if code == "" {
		fields["bankCode"] = "Bank code is required."
	}
	if !nubanRegex.MatchString(acct) {
		fields["accountNumber"] = "Account number must be 10 digits."
	}
	if len(fields) > 0 {
		return domain.ResolvedBankAccount{}, problem.Validation("Validation failed", fields)
	}

	cacheKey := code + ":" + acct
	if cached, ok := s.nubanCache.Get(cacheKey); ok {
		return cached, nil
	}
	resolved, err := s.payment.ResolveBankAccount(ctx, code, acct)
	if err != nil {
		return domain.ResolvedBankAccount{}, err
	}
	if banks, bErr := s.ListBanks(ctx, "NG"); bErr == nil {
		for _, b := range banks {
			if b.Code == code {
				resolved.BankName = b.Name
				break
			}
		}
	}
	s.nubanCache.Set(cacheKey, resolved)
	return resolved, nil
}

func (s *DestinationService) ListBeneficiaries(ctx context.Context, userID uuid.UUID) ([]BeneficiaryView, error) {
	items, err := s.destRepo.ListBeneficiariesByUser(ctx, nil, userID)
	if err != nil {
		return nil, problem.Internal(err)
	}
	out := make([]BeneficiaryView, 0, len(items))
	for _, b := range items {
		out = append(out, BeneficiaryView{
			ID:                  b.ID,
			Name:                b.Name,
			BankCode:            b.BankCode,
			BankName:            b.BankName,
			AccountNumber:       nil, // Masked by default in list view.
			MaskedAccountNumber: security.MaskIdentifier(b.AccountNumber),
			AccountName:         b.AccountName,
			Category:            b.Category,
			Narration:           b.Narration,
			Status:              b.Status,
			CreatedAt:           b.CreatedAt,
		})
	}
	return out, nil
}

func (s *DestinationService) CreateBeneficiary(ctx context.Context, userID uuid.UUID, name, bankCode, accountNumber, category string, narration *string, ip, ua *string) (BeneficiaryView, error) {
	code := strings.TrimSpace(bankCode)
	acct := strings.TrimSpace(accountNumber)
	cat := strings.TrimSpace(category)
	alias := strings.TrimSpace(name)

	fields := map[string]string{}
	if code == "" {
		fields["bankCode"] = "Select a bank."
	}
	if !nubanRegex.MatchString(acct) {
		fields["accountNumber"] = "Account number must be 10 digits."
	}
	if cat == "" || len(cat) > 32 {
		fields["category"] = "Category is required (max 32 characters)."
	}
	var narPtr *string
	if narration != nil && strings.TrimSpace(*narration) != "" {
		n := strings.TrimSpace(*narration)
		if len(n) > 120 {
			fields["narration"] = "Narration must be 120 characters or fewer."
		} else {
			narPtr = &n
		}
	}
	if len(fields) > 0 {
		return BeneficiaryView{}, problem.Validation("Validation failed", fields)
	}

	resolved, err := s.ResolveBankAccount(ctx, code, acct)
	if err != nil {
		return BeneficiaryView{}, err
	}
	if alias == "" {
		alias = resolved.AccountName
	}

	created, err := s.destRepo.CreateBeneficiary(ctx, nil, domain.Beneficiary{
		UserID:        userID,
		Name:          alias,
		BankCode:      resolved.BankCode,
		BankName:      resolved.BankName,
		AccountNumber: resolved.AccountNumber,
		AccountName:   resolved.AccountName,
		Category:      cat,
		Narration:     narPtr,
	})
	if err != nil {
		if errors.Is(err, postgres.ErrBeneficiaryExists) {
			return BeneficiaryView{}, problem.Conflict("BENEFICIARY_EXISTS", "This bank account is already saved as a beneficiary.")
		}
		return BeneficiaryView{}, problem.Internal(err)
	}
	s.audit.Record(ctx, nil, &userID, string(domain.RoleCustomer), "BENEFICIARY_CREATED", "BENEFICIARY", created.ID.String(), map[string]any{"bank": created.BankName}, ip, ua)
	rawAcct := created.AccountNumber
	return BeneficiaryView{
		ID:                  created.ID,
		Name:                created.Name,
		BankCode:            created.BankCode,
		BankName:            created.BankName,
		AccountNumber:       &rawAcct,
		MaskedAccountNumber: security.MaskIdentifier(created.AccountNumber),
		AccountName:         created.AccountName,
		Category:            created.Category,
		Narration:           created.Narration,
		Status:              created.Status,
		CreatedAt:           created.CreatedAt,
	}, nil
}

func (s *DestinationService) GetBeneficiaryDetail(ctx context.Context, userID, beneficiaryID uuid.UUID) (BeneficiaryView, error) {
	b, err := s.destRepo.GetBeneficiaryByIDForUser(ctx, nil, userID, beneficiaryID)
	if err != nil || b.Status == domain.BeneficiaryDeleted {
		return BeneficiaryView{}, problem.NotFound("BENEFICIARY_NOT_FOUND", "Beneficiary not found.")
	}
	totalAlloc, err := s.destRepo.GetBeneficiaryTotalAllocated(ctx, userID, beneficiaryID)
	if err != nil {
		return BeneficiaryView{}, problem.Internal(err)
	}
	rawAcct := b.AccountNumber
	return BeneficiaryView{
		ID:                  b.ID,
		Name:                b.Name,
		BankCode:            b.BankCode,
		BankName:            b.BankName,
		AccountNumber:       &rawAcct,
		MaskedAccountNumber: security.MaskIdentifier(b.AccountNumber),
		AccountName:         b.AccountName,
		Category:            b.Category,
		Narration:           b.Narration,
		Status:              b.Status,
		TotalAllocatedMinor: &totalAlloc,
		CreatedAt:           b.CreatedAt,
	}, nil
}

func (s *DestinationService) UpdateBeneficiary(ctx context.Context, userID, beneficiaryID uuid.UUID, name *string, category *string, narration *string, status *domain.BeneficiaryStatus, ip, ua *string) (BeneficiaryView, error) {
	existing, err := s.destRepo.GetBeneficiaryByIDForUser(ctx, nil, userID, beneficiaryID)
	if err != nil || existing.Status == domain.BeneficiaryDeleted {
		return BeneficiaryView{}, problem.NotFound("BENEFICIARY_NOT_FOUND", "Beneficiary not found.")
	}

	nextCat := existing.Category
	if category != nil && strings.TrimSpace(*category) != "" {
		nextCat = strings.TrimSpace(*category)
	}
	nextNar := existing.Narration
	if narration != nil {
		trimmed := strings.TrimSpace(*narration)
		if trimmed == "" {
			nextNar = nil
		} else {
			nextNar = &trimmed
		}
	}
	nextStatus := existing.Status
	if status != nil {
		if *status != domain.BeneficiaryActive && *status != domain.BeneficiaryPaused {
			return BeneficiaryView{}, problem.BadRequest("INVALID_BENEFICIARY_STATUS", "Status must be ACTIVE or PAUSED.")
		}
		nextStatus = *status
	}
	var nextName *string
	if name != nil && strings.TrimSpace(*name) != "" {
		n := strings.TrimSpace(*name)
		nextName = &n
	}

	if _, err := s.destRepo.UpdateBeneficiary(ctx, nil, userID, beneficiaryID, nextName, nextCat, nextNar, nextStatus); err != nil {
		return BeneficiaryView{}, problem.Internal(err)
	}
	s.audit.Record(ctx, nil, &userID, string(domain.RoleCustomer), "BENEFICIARY_UPDATED", "BENEFICIARY", beneficiaryID.String(), map[string]any{"status": string(nextStatus)}, ip, ua)
	return s.GetBeneficiaryDetail(ctx, userID, beneficiaryID)
}

func (s *DestinationService) DeleteBeneficiary(ctx context.Context, userID, beneficiaryID uuid.UUID, ip, ua *string) error {
	return s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if err := s.destRepo.SoftDeleteBeneficiary(ctx, tx, userID, beneficiaryID); err != nil {
			if errors.Is(err, postgres.ErrNotFound) {
				return problem.NotFound("BENEFICIARY_NOT_FOUND", "Beneficiary not found.")
			}
			return problem.Internal(err)
		}
		if rule, err := s.splitRepo.GetRuleByDestination(ctx, tx, userID, domain.DestBeneficiary, beneficiaryID); err == nil {
			_ = s.splitRepo.SoftDeleteRule(ctx, tx, userID, rule.ID)
		}
		s.audit.Record(ctx, tx, &userID, string(domain.RoleCustomer), "BENEFICIARY_DELETED", "BENEFICIARY", beneficiaryID.String(), nil, ip, ua)
		return nil
	})
}

func (s *DestinationService) ListBeneficiaryTransfers(ctx context.Context, userID, beneficiaryID uuid.UUID, page, size int) ([]domain.ExternalTransfer, int64, error) {
	if _, err := s.destRepo.GetBeneficiaryByIDForUser(ctx, nil, userID, beneficiaryID); err != nil {
		return nil, 0, problem.NotFound("BENEFICIARY_NOT_FOUND", "Beneficiary not found.")
	}
	if page < 0 {
		page = 0
	}
	if size < 1 {
		size = 10
	}
	if size > 50 {
		size = 50
	}
	return s.destRepo.ListTransfersForBeneficiary(ctx, userID, beneficiaryID, page, size)
}
