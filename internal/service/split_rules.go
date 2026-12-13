package service

import (
	"context"
	"errors"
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

type SplitRuleService struct {
	txMgr      *db.TxManager
	userRepo   *postgres.UserRepository
	salaryRepo *postgres.SalaryAccountRepository
	destRepo   *postgres.DestinationRepository
	splitRepo  *postgres.SplitRepository
	ledgerRepo *postgres.LedgerRepository
	audit      *AuditService
}

func NewSplitRuleService(
	txMgr *db.TxManager,
	userRepo *postgres.UserRepository,
	salaryRepo *postgres.SalaryAccountRepository,
	destRepo *postgres.DestinationRepository,
	splitRepo *postgres.SplitRepository,
	ledgerRepo *postgres.LedgerRepository,
	audit *AuditService,
) *SplitRuleService {
	return &SplitRuleService{
		txMgr:      txMgr,
		userRepo:   userRepo,
		salaryRepo: salaryRepo,
		destRepo:   destRepo,
		splitRepo:  splitRepo,
		ledgerRepo: ledgerRepo,
		audit:      audit,
	}
}

type SplitRuleView struct {
	ID                  uuid.UUID              `json:"id"`
	Name                string                 `json:"name"`
	DestinationType     domain.DestinationType `json:"destinationType"`
	DestinationID       uuid.UUID              `json:"destinationId"`
	DestinationName     string                 `json:"destinationName"`
	DestinationSubtitle string                 `json:"destinationSubtitle"`
	AllocationType      domain.AllocationType  `json:"allocationType"`
	FixedAmountMinor    *money.MinorUnits      `json:"fixedAmountMinor"`
	PercentageBPS       *money.BasisPoints     `json:"percentageBps"`
	Priority            int16                  `json:"priority"`
	Status              domain.SplitRuleStatus `json:"status"`
	CurrencyCode        string                 `json:"currencyCode"`
	ProjectedMinor      money.MinorUnits       `json:"projectedAmountMinor"`
	AllocatedThisMonth  money.MinorUnits       `json:"allocatedThisMonthMinor"`
	CreatedAt           time.Time              `json:"createdAt"`
}

type AvailableDestinationView struct {
	DestinationType domain.DestinationType `json:"destinationType"`
	DestinationID   uuid.UUID              `json:"destinationId"`
	Name            string                 `json:"name"`
	Subtitle        string                 `json:"subtitle"`
	HasRule         bool                   `json:"hasRule"`
	ExistingRuleID  *uuid.UUID             `json:"existingRuleId,omitempty"`
}

type SplitRulesOverviewResponse struct {
	BaselineSalaryMinor            money.MinorUnits           `json:"baselineSalaryMinor"`
	TotalSalaryBalanceMinor        money.MinorUnits           `json:"totalSalaryBalanceMinor"`
	SplittableAvailableMinor       money.MinorUnits           `json:"splittableAvailableMinor"`
	ReturnedWalletFundsExcluded    money.MinorUnits           `json:"returnedWalletFundsExcludedMinor"`
	ProjectedAllocatedMinor        money.MinorUnits           `json:"projectedAllocatedMinor"`
	ProjectedRemainderMinor        money.MinorUnits           `json:"projectedRemainderMinor"`
	ActivePercentageBPSTotal       int32                      `json:"activePercentageBpsTotal"`
	CurrencyCode                   string                     `json:"currencyCode"`
	Rules                          []SplitRuleView            `json:"rules"`
	AvailableDestinations          []AvailableDestinationView `json:"availableDestinations"`
}

type CreateSplitRuleInput struct {
	Name             string
	DestinationType  domain.DestinationType
	DestinationID    uuid.UUID
	AllocationType   domain.AllocationType
	FixedAmountMinor *money.MinorUnits
	PercentageBPS    *money.BasisPoints
	Priority         int16
	Status           *domain.SplitRuleStatus
}

type UpdateSplitRuleInput struct {
	Name             string
	AllocationType   domain.AllocationType
	FixedAmountMinor *money.MinorUnits
	PercentageBPS    *money.BasisPoints
	Priority         int16
	Status           *domain.SplitRuleStatus
}

func (s *SplitRuleService) ensureCanActivate(ctx context.Context, db postgres.DBTX, userID uuid.UUID) error {
	user, err := s.userRepo.GetByID(ctx, db, userID)
	if err != nil {
		return problem.NotFound("USER_NOT_FOUND", "User not found.")
	}
	if user.KYCStatus != domain.KYCApproved {
		return problem.Forbidden("KYC_NOT_APPROVED", "Complete KYC approval before activating a split rule.")
	}
	sal, err := s.salaryRepo.GetByUserID(ctx, db, userID)
	if err != nil || sal.Status != domain.SalaryAccountActive {
		return problem.Forbidden("SALARY_ACCOUNT_NOT_ACTIVE", "An active salary account is required before activating a split rule.")
	}
	return nil
}

func validateRuleFields(name string, allocType domain.AllocationType, fixed *money.MinorUnits, bps *money.BasisPoints, priority int16) error {
	fields := map[string]string{}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || len(trimmed) > 100 {
		fields["name"] = "Rule name must be 1-100 characters."
	}
	switch allocType {
	case domain.AllocFixed:
		if fixed == nil || *fixed <= 0 {
			fields["fixedAmountMinor"] = "Fixed amount must be greater than zero."
		}
		if bps != nil {
			fields["percentageBps"] = "Percentage cannot be set for a fixed rule."
		}
	case domain.AllocPercentage:
		if bps == nil || *bps < 1 || *bps > money.MaxBasisPoints {
			fields["percentageBps"] = "Percentage must be between 0.01% and 100%."
		}
		if fixed != nil {
			fields["fixedAmountMinor"] = "Fixed amount cannot be set for a percentage rule."
		}
	default:
		fields["allocationType"] = "Allocation type must be FIXED or PERCENTAGE."
	}
	if priority < 1 || priority > 10 {
		fields["priority"] = "Priority must be between 1 and 10."
	}
	if len(fields) > 0 {
		return problem.Validation("Validation failed", fields)
	}
	return nil
}

func (s *SplitRuleService) GetOverview(ctx context.Context, userID uuid.UUID, status, search string) (SplitRulesOverviewResponse, error) {
	allRules, err := s.splitRepo.ListRulesByUser(ctx, nil, userID, "ALL", "")
	if err != nil {
		return SplitRulesOverviewResponse{}, problem.Internal(err)
	}
	filteredRules, err := s.splitRepo.ListRulesByUser(ctx, nil, userID, status, search)
	if err != nil {
		return SplitRulesOverviewResponse{}, problem.Internal(err)
	}

	wallets, err := s.destRepo.ListActiveWalletsByUser(ctx, nil, userID)
	if err != nil {
		return SplitRulesOverviewResponse{}, problem.Internal(err)
	}
	beneficiaries, err := s.destRepo.ListBeneficiariesByUser(ctx, nil, userID)
	if err != nil {
		return SplitRulesOverviewResponse{}, problem.Internal(err)
	}

	walletMap := make(map[uuid.UUID]domain.Wallet, len(wallets))
	for _, w := range wallets {
		walletMap[w.ID] = w
	}
	benMap := make(map[uuid.UUID]domain.Beneficiary, len(beneficiaries))
	for _, b := range beneficiaries {
		benMap[b.ID] = b
	}
	ruleByDest := make(map[string]uuid.UUID, len(allRules))
	for _, r := range allRules {
		ruleByDest[string(r.DestinationType)+":"+r.DestinationID.String()] = r.ID
	}

	var salaryBalance, splittable money.MinorUnits
	if salAcct, err := s.ledgerRepo.EnsureUserAccount(ctx, nil, userID, domain.LedgerUserSalary, money.DefaultCurrency); err == nil {
		if bal, bErr := s.ledgerRepo.GetAccountBalance(ctx, nil, salAcct.ID); bErr == nil {
			salaryBalance = bal
		}
	}
	unallocatedSum, _ := s.splitRepo.SumUnallocatedForUser(ctx, nil, userID)
	if unallocatedSum < salaryBalance {
		splittable = unallocatedSum
	} else {
		splittable = salaryBalance
	}
	excludedReturned := salaryBalance - splittable
	if excludedReturned < 0 {
		excludedReturned = 0
	}

	var baseline money.MinorUnits
	if latestDep, err := s.splitRepo.GetLatestDeposit(ctx, nil, userID); err == nil {
		baseline = latestDep.AmountMinor
	} else if salRec, err := s.salaryRepo.GetByUserID(ctx, nil, userID); err == nil && salRec.ExpectedSalaryMinor != nil {
		baseline = *salRec.ExpectedSalaryMinor
	}

	now := time.Now().UTC()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	monthlyByRule, _ := s.splitRepo.MonthlyAllocatedByRule(ctx, userID, monthStart)

	var activeBPSTotal int32
	var projectedAllocated money.MinorUnits
	remainingForProjection := baseline
	for _, r := range allRules {
		if r.Status != domain.RuleActive {
			continue
		}
		if r.AllocationType == domain.AllocPercentage && r.PercentageBPS != nil {
			activeBPSTotal += int32(*r.PercentageBPS)
		}
		reqAmt := computeRequestedAmount(baseline, r)
		if reqAmt > 0 && reqAmt <= remainingForProjection {
			projectedAllocated += reqAmt
			remainingForProjection -= reqAmt
		}
	}

	ruleViews := make([]SplitRuleView, 0, len(filteredRules))
	for _, r := range filteredRules {
		destName, destSub := resolveDestinationMeta(r.DestinationType, r.DestinationID, walletMap, benMap)
		ruleViews = append(ruleViews, SplitRuleView{
			ID:                  r.ID,
			Name:                r.Name,
			DestinationType:     r.DestinationType,
			DestinationID:       r.DestinationID,
			DestinationName:     destName,
			DestinationSubtitle: destSub,
			AllocationType:      r.AllocationType,
			FixedAmountMinor:    r.FixedAmountMinor,
			PercentageBPS:       r.PercentageBPS,
			Priority:            r.Priority,
			Status:              r.Status,
			CurrencyCode:        r.CurrencyCode,
			ProjectedMinor:      computeRequestedAmount(baseline, r),
			AllocatedThisMonth:  monthlyByRule[r.ID],
			CreatedAt:           r.CreatedAt,
		})
	}

	availDests := make([]AvailableDestinationView, 0, len(wallets)+len(beneficiaries))
	for _, w := range wallets {
		key := string(domain.DestWallet) + ":" + w.ID.String()
		var existingID *uuid.UUID
		if rid, ok := ruleByDest[key]; ok {
			existingID = &rid
		}
		availDests = append(availDests, AvailableDestinationView{
			DestinationType: domain.DestWallet,
			DestinationID:   w.ID,
			Name:            w.Name,
			Subtitle:        "Internal Wallet • " + string(w.Category),
			HasRule:         existingID != nil,
			ExistingRuleID:  existingID,
		})
	}
	for _, b := range beneficiaries {
		key := string(domain.DestBeneficiary) + ":" + b.ID.String()
		var existingID *uuid.UUID
		if rid, ok := ruleByDest[key]; ok {
			existingID = &rid
		}
		availDests = append(availDests, AvailableDestinationView{
			DestinationType: domain.DestBeneficiary,
			DestinationID:   b.ID,
			Name:            b.Name,
			Subtitle:        b.BankName + " • " + security.MaskIdentifier(b.AccountNumber),
			HasRule:         existingID != nil,
			ExistingRuleID:  existingID,
		})
	}

	return SplitRulesOverviewResponse{
		BaselineSalaryMinor:         baseline,
		TotalSalaryBalanceMinor:     salaryBalance,
		SplittableAvailableMinor:    splittable,
		ReturnedWalletFundsExcluded: excludedReturned,
		ProjectedAllocatedMinor:     projectedAllocated,
		ProjectedRemainderMinor:     baseline - projectedAllocated,
		ActivePercentageBPSTotal:    activeBPSTotal,
		CurrencyCode:                money.DefaultCurrency,
		Rules:                       ruleViews,
		AvailableDestinations:       availDests,
	}, nil
}

func (s *SplitRuleService) CreateRule(ctx context.Context, userID uuid.UUID, in CreateSplitRuleInput, ip, ua *string) (SplitRuleView, error) {
	if err := validateRuleFields(in.Name, in.AllocationType, in.FixedAmountMinor, in.PercentageBPS, in.Priority); err != nil {
		return SplitRuleView{}, err
	}

	status := domain.RuleActive
	if in.Status != nil {
		status = *in.Status
	} else {
		// Default to DRAFT if user has not completed KYC yet, otherwise ACTIVE.
		if err := s.ensureCanActivate(ctx, nil, userID); err != nil {
			status = domain.RuleDraft
		}
	}
	if status != domain.RuleDraft && status != domain.RuleActive && status != domain.RulePaused {
		return SplitRuleView{}, problem.BadRequest("INVALID_RULE_STATUS", "Rule status must be DRAFT, ACTIVE, or PAUSED.")
	}
	if status == domain.RuleActive {
		if err := s.ensureCanActivate(ctx, nil, userID); err != nil {
			return SplitRuleView{}, err
		}
	}

	var destName, destSub string
	switch in.DestinationType {
	case domain.DestWallet:
		w, err := s.destRepo.GetWalletByIDForUser(ctx, nil, userID, in.DestinationID)
		if err != nil || w.Archived {
			return SplitRuleView{}, problem.NotFound("DESTINATION_NOT_FOUND", "Target wallet not found.")
		}
		destName = w.Name
		destSub = "Internal Wallet • " + string(w.Category)
	case domain.DestBeneficiary:
		b, err := s.destRepo.GetBeneficiaryByIDForUser(ctx, nil, userID, in.DestinationID)
		if err != nil || b.Status == domain.BeneficiaryDeleted {
			return SplitRuleView{}, problem.NotFound("DESTINATION_NOT_FOUND", "Target beneficiary not found.")
		}
		if b.Status == domain.BeneficiaryPaused && status == domain.RuleActive {
			return SplitRuleView{}, problem.Unprocessable("DESTINATION_PAUSED", "Resume this beneficiary before activating a split rule for it.")
		}
		destName = b.Name
		destSub = b.BankName + " • " + security.MaskIdentifier(b.AccountNumber)
	default:
		return SplitRuleView{}, problem.BadRequest("INVALID_DESTINATION_TYPE", "Destination type must be WALLET or BENEFICIARY.")
	}

	var created domain.SplitRule
	err := s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if existing, err := s.splitRepo.GetRuleByDestination(ctx, tx, userID, in.DestinationType, in.DestinationID); err == nil {
			appErr := problem.Conflict("RULE_ALREADY_EXISTS_FOR_DESTINATION", "This destination already has a split rule. Reconfigure the existing rule instead.")
			appErr.Extensions = map[string]any{
				"existingRuleId":   existing.ID.String(),
				"existingRuleName": existing.Name,
			}
			return appErr
		}

		if status == domain.RuleActive && in.AllocationType == domain.AllocPercentage && in.PercentageBPS != nil {
			if err := s.checkActivePercentageCap(ctx, tx, userID, nil, *in.PercentageBPS); err != nil {
				return err
			}
		}

		r, err := s.splitRepo.CreateRule(ctx, tx, domain.SplitRule{
			UserID:           userID,
			Name:             strings.TrimSpace(in.Name),
			DestinationType:  in.DestinationType,
			DestinationID:    in.DestinationID,
			AllocationType:   in.AllocationType,
			FixedAmountMinor: in.FixedAmountMinor,
			PercentageBPS:    in.PercentageBPS,
			Priority:         in.Priority,
			Status:           status,
			CurrencyCode:     money.DefaultCurrency,
		})
		if err != nil {
			if errors.Is(err, postgres.ErrRuleExistsForDest) {
				return problem.Conflict("RULE_ALREADY_EXISTS_FOR_DESTINATION", "This destination already has a split rule.")
			}
			return problem.Internal(err)
		}
		created = r
		s.audit.Record(ctx, tx, &userID, string(domain.RoleCustomer), "SPLIT_RULE_CREATED", "SPLIT_RULE", r.ID.String(), map[string]any{"status": string(r.Status)}, ip, ua)
		return nil
	})
	if err != nil {
		return SplitRuleView{}, err
	}

	return SplitRuleView{
		ID:                  created.ID,
		Name:                created.Name,
		DestinationType:     created.DestinationType,
		DestinationID:       created.DestinationID,
		DestinationName:     destName,
		DestinationSubtitle: destSub,
		AllocationType:      created.AllocationType,
		FixedAmountMinor:    created.FixedAmountMinor,
		PercentageBPS:       created.PercentageBPS,
		Priority:            created.Priority,
		Status:              created.Status,
		CurrencyCode:        created.CurrencyCode,
		CreatedAt:           created.CreatedAt,
	}, nil
}

func (s *SplitRuleService) UpdateRule(ctx context.Context, userID, ruleID uuid.UUID, in UpdateSplitRuleInput, ip, ua *string) (SplitRuleView, error) {
	if err := validateRuleFields(in.Name, in.AllocationType, in.FixedAmountMinor, in.PercentageBPS, in.Priority); err != nil {
		return SplitRuleView{}, err
	}

	var updated domain.SplitRule
	err := s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		existing, err := s.splitRepo.GetRuleByIDForUser(ctx, tx, userID, ruleID)
		if err != nil {
			if errors.Is(err, postgres.ErrNotFound) {
				return problem.NotFound("SPLIT_RULE_NOT_FOUND", "Split rule not found.")
			}
			return problem.Internal(err)
		}

		nextStatus := existing.Status
		if in.Status != nil {
			nextStatus = *in.Status
		}
		if nextStatus == domain.RuleActive {
			if err := s.ensureCanActivate(ctx, tx, userID); err != nil {
				return err
			}
			if in.AllocationType == domain.AllocPercentage && in.PercentageBPS != nil {
				if err := s.checkActivePercentageCap(ctx, tx, userID, &ruleID, *in.PercentageBPS); err != nil {
					return err
				}
			}
		}

		existing.Name = strings.TrimSpace(in.Name)
		existing.AllocationType = in.AllocationType
		existing.FixedAmountMinor = in.FixedAmountMinor
		existing.PercentageBPS = in.PercentageBPS
		existing.Priority = in.Priority
		existing.Status = nextStatus

		rec, err := s.splitRepo.UpdateRule(ctx, tx, existing)
		if err != nil {
			return problem.Internal(err)
		}
		updated = rec
		s.audit.Record(ctx, tx, &userID, string(domain.RoleCustomer), "SPLIT_RULE_UPDATED", "SPLIT_RULE", rec.ID.String(), map[string]any{"status": string(rec.Status)}, ip, ua)
		return nil
	})
	if err != nil {
		return SplitRuleView{}, err
	}
	return s.hydrateSingleRuleView(ctx, userID, updated), nil
}

func (s *SplitRuleService) UpdateRuleStatus(ctx context.Context, userID, ruleID uuid.UUID, status domain.SplitRuleStatus, ip, ua *string) (SplitRuleView, error) {
	if status != domain.RuleActive && status != domain.RulePaused && status != domain.RuleDraft {
		return SplitRuleView{}, problem.BadRequest("INVALID_RULE_STATUS", "Status must be DRAFT, ACTIVE, or PAUSED.")
	}

	var updated domain.SplitRule
	err := s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		existing, err := s.splitRepo.GetRuleByIDForUser(ctx, tx, userID, ruleID)
		if err != nil {
			if errors.Is(err, postgres.ErrNotFound) {
				return problem.NotFound("SPLIT_RULE_NOT_FOUND", "Split rule not found.")
			}
			return problem.Internal(err)
		}
		if status == domain.RuleActive {
			if err := s.ensureCanActivate(ctx, tx, userID); err != nil {
				return err
			}
			if existing.AllocationType == domain.AllocPercentage && existing.PercentageBPS != nil {
				if err := s.checkActivePercentageCap(ctx, tx, userID, &ruleID, *existing.PercentageBPS); err != nil {
					return err
				}
			}
		}
		rec, err := s.splitRepo.UpdateRuleStatus(ctx, tx, userID, ruleID, status)
		if err != nil {
			return problem.Internal(err)
		}
		updated = rec
		s.audit.Record(ctx, tx, &userID, string(domain.RoleCustomer), "SPLIT_RULE_STATUS_UPDATED", "SPLIT_RULE", ruleID.String(), map[string]any{"status": string(status)}, ip, ua)
		return nil
	})
	if err != nil {
		return SplitRuleView{}, err
	}
	return s.hydrateSingleRuleView(ctx, userID, updated), nil
}

func (s *SplitRuleService) DeleteRule(ctx context.Context, userID, ruleID uuid.UUID, ip, ua *string) error {
	if err := s.splitRepo.SoftDeleteRule(ctx, nil, userID, ruleID); err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return problem.NotFound("SPLIT_RULE_NOT_FOUND", "Split rule not found.")
		}
		return problem.Internal(err)
	}
	s.audit.Record(ctx, nil, &userID, string(domain.RoleCustomer), "SPLIT_RULE_DELETED", "SPLIT_RULE", ruleID.String(), nil, ip, ua)
	return nil
}

func (s *SplitRuleService) checkActivePercentageCap(ctx context.Context, db postgres.DBTX, userID uuid.UUID, excludeRuleID *uuid.UUID, newBPS money.BasisPoints) error {
	rules, err := s.splitRepo.ListRulesByUser(ctx, db, userID, "ACTIVE", "")
	if err != nil {
		return problem.Internal(err)
	}
	sum := int32(newBPS)
	for _, r := range rules {
		if excludeRuleID != nil && r.ID == *excludeRuleID {
			continue
		}
		if r.AllocationType == domain.AllocPercentage && r.PercentageBPS != nil {
			sum += int32(*r.PercentageBPS)
		}
	}
	if sum > int32(money.MaxBasisPoints) {
		return problem.Unprocessable("PERCENTAGE_TOTAL_EXCEEDED", "Total active percentage split rules cannot exceed 100%.")
	}
	return nil
}

func (s *SplitRuleService) hydrateSingleRuleView(ctx context.Context, userID uuid.UUID, r domain.SplitRule) SplitRuleView {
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
	name, sub := resolveDestinationMeta(r.DestinationType, r.DestinationID, wMap, bMap)
	return SplitRuleView{
		ID:                  r.ID,
		Name:                r.Name,
		DestinationType:     r.DestinationType,
		DestinationID:       r.DestinationID,
		DestinationName:     name,
		DestinationSubtitle: sub,
		AllocationType:      r.AllocationType,
		FixedAmountMinor:    r.FixedAmountMinor,
		PercentageBPS:       r.PercentageBPS,
		Priority:            r.Priority,
		Status:              r.Status,
		CurrencyCode:        r.CurrencyCode,
		CreatedAt:           r.CreatedAt,
	}
}

func resolveDestinationMeta(destType domain.DestinationType, destID uuid.UUID, wallets map[uuid.UUID]domain.Wallet, bens map[uuid.UUID]domain.Beneficiary) (string, string) {
	if destType == domain.DestWallet {
		if w, ok := wallets[destID]; ok {
			return w.Name, "Internal Wallet • " + string(w.Category)
		}
		return "Archived Wallet", "Internal Wallet"
	}
	if b, ok := bens[destID]; ok {
		return b.Name, b.BankName + " • " + security.MaskIdentifier(b.AccountNumber)
	}
	return "Removed Beneficiary", "External Bank"
}

func computeRequestedAmount(baseSalary money.MinorUnits, r domain.SplitRule) money.MinorUnits {
	if r.AllocationType == domain.AllocFixed && r.FixedAmountMinor != nil {
		return *r.FixedAmountMinor
	}
	if r.AllocationType == domain.AllocPercentage && r.PercentageBPS != nil && baseSalary > 0 {
		amt, err := money.AllocatePercentage(baseSalary, *r.PercentageBPS)
		if err == nil {
			return amt
		}
	}
	return 0
}
