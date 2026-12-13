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
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/db"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/security"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/repository/postgres"
)

var (
	countryRegex = regexp.MustCompile(`^[A-Za-z]{2}$`)
	phoneRegex   = regexp.MustCompile(`^\+?[0-9\s-]{7,20}$`)
	ngIDRegex    = regexp.MustCompile(`^\d{11}$`)
)

const expectedPaydayDisclaimer = "Expected date only — splits execute only when a salary deposit is confirmed."

type OnboardingService struct {
	txMgr      *db.TxManager
	userRepo   *postgres.UserRepository
	kycRepo    *postgres.KYCRepository
	salaryRepo *postgres.SalaryAccountRepository
	ledgerRepo *postgres.LedgerRepository
	kyc        domain.KYCVerifier
	payment    domain.PaymentGateway
	audit      *AuditService
}

func NewOnboardingService(
	txMgr *db.TxManager,
	userRepo *postgres.UserRepository,
	kycRepo *postgres.KYCRepository,
	salaryRepo *postgres.SalaryAccountRepository,
	ledgerRepo *postgres.LedgerRepository,
	kyc domain.KYCVerifier,
	payment domain.PaymentGateway,
	audit *AuditService,
) *OnboardingService {
	return &OnboardingService{
		txMgr:      txMgr,
		userRepo:   userRepo,
		kycRepo:    kycRepo,
		salaryRepo: salaryRepo,
		ledgerRepo: ledgerRepo,
		kyc:        kyc,
		payment:    payment,
		audit:      audit,
	}
}

type KYCSummaryView struct {
	ID                uuid.UUID        `json:"id"`
	RegionCode        string           `json:"regionCode"`
	ProviderName      string           `json:"providerName"`
	IDType            domain.KYCIdType `json:"idType"`
	IDMasked          string           `json:"idMasked"`
	Status            domain.KYCStatus `json:"status"`
	LivenessPassed    bool             `json:"livenessPassed"`
	FailureReason     *string          `json:"failureReason"`
	VerifiedAt        *time.Time       `json:"verifiedAt"`
	CreatedAt         time.Time        `json:"createdAt"`
}

type SalaryAccountSummary struct {
	ID                  uuid.UUID                  `json:"id"`
	ProviderName        string                     `json:"providerName"`
	BankName            string                     `json:"bankName"`
	AccountNumber       string                     `json:"accountNumber"`
	AccountName         string                     `json:"accountName"`
	CurrencyCode        string                     `json:"currencyCode"`
	Status              domain.SalaryAccountStatus `json:"status"`
	EmployerName        *string                    `json:"employerName"`
	ExpectedSalaryMinor *money.MinorUnits          `json:"expectedSalaryMinor"`
	ExpectedSalaryDay   *int16                     `json:"expectedSalaryDay"`
	NextExpectedPayday  *string                    `json:"nextExpectedPayday"`
	Disclaimer          string                     `json:"disclaimer"`
	ProvisionedAt       *time.Time                 `json:"provisionedAt"`
}

type OnboardingStatusResponse struct {
	ProfileCompleted         bool                  `json:"profileCompleted"`
	IdentitySubmitted        bool                  `json:"identitySubmitted"`
	LivenessPassed           bool                  `json:"livenessPassed"`
	KYCApproved              bool                  `json:"kycApproved"`
	SalaryAccountProvisioned bool                  `json:"salaryAccountProvisioned"`
	SalaryScheduleConfigured bool                  `json:"salaryScheduleConfigured"`
	NextStep                 string                `json:"nextStep"`
	KYCStatus                domain.KYCStatus      `json:"kycStatus"`
	CountryCode              *string               `json:"countryCode"`
	CurrencyCode             string                `json:"currencyCode"`
	PhoneNumber              *string               `json:"phoneNumber"`
	LatestKYC                *KYCSummaryView       `json:"latestKyc"`
	SalaryAccount            *SalaryAccountSummary `json:"salaryAccount"`
}

type LivenessResponse struct {
	KYC           KYCSummaryView        `json:"kyc"`
	SalaryAccount *SalaryAccountSummary `json:"salaryAccount"`
}

type SalaryAccountViewResponse struct {
	Provisioned bool                  `json:"provisioned"`
	KYCStatus   domain.KYCStatus      `json:"kycStatus"`
	Account     *SalaryAccountSummary `json:"account"`
}

func toKYCSummaryView(k domain.KYCVerification) KYCSummaryView {
	return KYCSummaryView{
		ID:             k.ID,
		RegionCode:     k.RegionCode,
		ProviderName:   k.ProviderName,
		IDType:         k.IDType,
		IDMasked:       k.IDMasked,
		Status:         k.Status,
		LivenessPassed: k.LivenessPassed,
		FailureReason:  k.FailureReason,
		VerifiedAt:     k.VerifiedAt,
		CreatedAt:      k.CreatedAt,
	}
}

func toSalaryAccountSummary(s domain.SalaryAccount, tz string) SalaryAccountSummary {
	var nextPayday *string
	if s.ExpectedSalaryDay != nil {
		loc, err := time.LoadLocation(tz)
		if err != nil {
			loc = time.UTC
		}
		now := time.Now().In(loc)
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		d := ComputeNextExpectedPayday(today, int(*s.ExpectedSalaryDay)).Format("2006-01-02")
		nextPayday = &d
	}
	return SalaryAccountSummary{
		ID:                  s.ID,
		ProviderName:        s.ProviderName,
		BankName:            s.BankName,
		AccountNumber:       s.AccountNumber,
		AccountName:         s.AccountName,
		CurrencyCode:        s.CurrencyCode,
		Status:              s.Status,
		EmployerName:        s.EmployerName,
		ExpectedSalaryMinor: s.ExpectedSalaryMinor,
		ExpectedSalaryDay:   s.ExpectedSalaryDay,
		NextExpectedPayday:  nextPayday,
		Disclaimer:          expectedPaydayDisclaimer,
		ProvisionedAt:       s.ProvisionedAt,
	}
}

// ComputeNextExpectedPayday clamps expectedDay (1..31) to month length and rolls forward if today is past it.
func ComputeNextExpectedPayday(today time.Time, expectedDay int) time.Time {
	if expectedDay < 1 {
		expectedDay = 1
	}
	if expectedDay > 31 {
		expectedDay = 31
	}
	candidate := clampedDayOfMonth(today.Year(), today.Month(), expectedDay, today.Location())
	if today.After(candidate) {
		nextMonth := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, today.Location()).AddDate(0, 1, 0)
		candidate = clampedDayOfMonth(nextMonth.Year(), nextMonth.Month(), expectedDay, today.Location())
	}
	return candidate
}

func clampedDayOfMonth(year int, month time.Month, day int, loc *time.Location) time.Time {
	lastDay := time.Date(year, month+1, 0, 0, 0, 0, 0, loc).Day()
	if day > lastDay {
		day = lastDay
	}
	return time.Date(year, month, day, 0, 0, 0, 0, loc)
}

func (s *OnboardingService) GetStatus(ctx context.Context, userID uuid.UUID) (OnboardingStatusResponse, error) {
	user, err := s.userRepo.GetByID(ctx, nil, userID)
	if err != nil {
		return OnboardingStatusResponse{}, problem.NotFound("USER_NOT_FOUND", "User not found.")
	}

	var latestKYCPtr *KYCSummaryView
	var identitySubmitted, livenessPassed bool
	if kycRec, err := s.kycRepo.GetLatestByUserID(ctx, nil, userID); err == nil {
		v := toKYCSummaryView(kycRec)
		latestKYCPtr = &v
		identitySubmitted = kycRec.Status != domain.KYCRejected
		livenessPassed = kycRec.LivenessPassed
	}

	var salPtr *SalaryAccountSummary
	var provisioned, scheduleConfigured bool
	if salRec, err := s.salaryRepo.GetByUserID(ctx, nil, userID); err == nil {
		v := toSalaryAccountSummary(salRec, user.Timezone)
		salPtr = &v
		provisioned = salRec.Status == domain.SalaryAccountActive
		scheduleConfigured = salRec.ExpectedSalaryDay != nil && salRec.ExpectedSalaryMinor != nil
	}

	profileCompleted := user.CountryCode != nil && *user.CountryCode != "" && user.PhoneNumber != nil && *user.PhoneNumber != ""
	kycApproved := user.KYCStatus == domain.KYCApproved

	nextStep := "COMPLETE"
	switch {
	case !profileCompleted:
		nextStep = "PROFILE"
	case !kycApproved && !identitySubmitted:
		nextStep = "KYC"
	case !kycApproved && !livenessPassed && user.KYCStatus != domain.KYCPendingReview:
		nextStep = "LIVENESS"
	case !kycApproved:
		nextStep = "KYC"
	case !provisioned || !scheduleConfigured:
		nextStep = "SALARY_CONFIG"
	}

	return OnboardingStatusResponse{
		ProfileCompleted:         profileCompleted,
		IdentitySubmitted:        identitySubmitted,
		LivenessPassed:           livenessPassed,
		KYCApproved:              kycApproved,
		SalaryAccountProvisioned: provisioned,
		SalaryScheduleConfigured: scheduleConfigured,
		NextStep:                 nextStep,
		KYCStatus:                user.KYCStatus,
		CountryCode:              user.CountryCode,
		CurrencyCode:             user.CurrencyCode,
		PhoneNumber:              user.PhoneNumber,
		LatestKYC:                latestKYCPtr,
		SalaryAccount:            salPtr,
	}, nil
}

func (s *OnboardingService) UpdateProfile(ctx context.Context, userID uuid.UUID, countryCode, phoneNumber, currencyCode, timezone string, ip, ua *string) (OnboardingStatusResponse, error) {
	country := strings.ToUpper(strings.TrimSpace(countryCode))
	phone := strings.TrimSpace(phoneNumber)

	fields := map[string]string{}
	if !countryRegex.MatchString(country) {
		fields["countryCode"] = "Country code must be a 2-letter ISO code."
	}
	if !phoneRegex.MatchString(phone) {
		fields["phoneNumber"] = "Enter a valid phone number."
	}
	if len(fields) > 0 {
		return OnboardingStatusResponse{}, problem.Validation("Validation failed", fields)
	}

	defaultCurr, defaultTZ := countryDefaults(country)
	curr := strings.ToUpper(strings.TrimSpace(currencyCode))
	if curr == "" {
		curr = defaultCurr
	}
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		tz = defaultTZ
	}
	if _, err := time.LoadLocation(tz); err != nil {
		tz = defaultTZ
	}

	normalizedPhone := normalizePhone(phone)
	if _, err := s.userRepo.UpdateOnboardingProfile(ctx, nil, userID, country, normalizedPhone, curr, tz); err != nil {
		return OnboardingStatusResponse{}, problem.Internal(err)
	}
	s.audit.Record(ctx, nil, &userID, string(domain.RoleCustomer), "ONBOARDING_PROFILE_UPDATED", "USER", userID.String(), map[string]any{"countryCode": country}, ip, ua)
	return s.GetStatus(ctx, userID)
}

func (s *OnboardingService) VerifyIdentity(ctx context.Context, userID uuid.UUID, regionCode string, idType domain.KYCIdType, idValue string, ip, ua *string) (KYCSummaryView, error) {
	region := strings.ToUpper(strings.TrimSpace(regionCode))
	val := strings.TrimSpace(idValue)

	fields := map[string]string{}
	if region == "" || len(region) > 16 {
		fields["regionCode"] = "Region code is required."
	}
	switch idType {
	case domain.IDTypeBVN, domain.IDTypeNIN:
		if region == "NG" && !ngIDRegex.MatchString(val) {
			fields["idValue"] = "Enter an 11-digit Nigerian BVN or NIN."
		} else if len(val) < 5 || len(val) > 64 {
			fields["idValue"] = "Identity number must be 5-64 characters."
		}
	case domain.IDTypePassport, domain.IDTypeDriversLicense:
		if len(val) < 5 || len(val) > 64 {
			fields["idValue"] = "Document identifier must be 5-64 characters."
		}
	default:
		fields["idType"] = "Unsupported identity document type."
	}
	if len(fields) > 0 {
		return KYCSummaryView{}, problem.Validation("Validation failed", fields)
	}

	user, err := s.userRepo.GetByID(ctx, nil, userID)
	if err != nil {
		return KYCSummaryView{}, problem.NotFound("USER_NOT_FOUND", "User not found.")
	}

	res, err := s.kyc.VerifyIdentity(ctx, domain.IdentityCheckRequest{
		UserID:     userID,
		RegionCode: region,
		IDType:     idType,
		IDValue:    val,
		FirstName:  user.FirstName,
		LastName:   user.LastName,
	})
	if err != nil {
		return KYCSummaryView{}, problem.ServiceUnavailable("KYC_PROVIDER_UNAVAILABLE", "Identity verification service is temporarily unavailable.")
	}

	var failurePtr *string
	if res.FailureReason != "" {
		failurePtr = &res.FailureReason
	}
	var refPtr *string
	if res.ProviderReference != "" {
		refPtr = &res.ProviderReference
	}

	var saved domain.KYCVerification
	err = s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rec, err := s.kycRepo.Create(ctx, tx, domain.KYCVerification{
			UserID:            userID,
			RegionCode:        region,
			ProviderName:      res.ProviderName,
			IDType:            idType,
			IDMasked:          security.MaskIdentifier(val),
			IDHash:            security.SHA256Hex(region + ":" + string(idType) + ":" + val),
			ProviderReference: refPtr,
			Status:            res.Status,
			LivenessPassed:    false,
			FailureReason:     failurePtr,
		})
		if err != nil {
			return problem.Internal(err)
		}
		if _, err := s.userRepo.UpdateKYCStatus(ctx, tx, userID, res.Status); err != nil {
			return problem.Internal(err)
		}
		saved = rec
		s.audit.Record(ctx, tx, &userID, string(domain.RoleCustomer), "KYC_IDENTITY_SUBMITTED", "KYC", rec.ID.String(), map[string]any{"status": string(res.Status), "provider": res.ProviderName}, ip, ua)
		return nil
	})
	if err != nil {
		return KYCSummaryView{}, err
	}

	if saved.Status == domain.KYCRejected {
		msg := "Identity verification was rejected."
		if saved.FailureReason != nil {
			msg = *saved.FailureReason
		}
		return KYCSummaryView{}, problem.Unprocessable("KYC_VERIFICATION_REJECTED", msg)
	}
	return toKYCSummaryView(saved), nil
}

func (s *OnboardingService) VerifyLiveness(ctx context.Context, userID uuid.UUID, selfieBase64 string, ip, ua *string) (LivenessResponse, error) {
	if strings.TrimSpace(selfieBase64) == "" {
		return LivenessResponse{}, problem.Validation("Validation failed", map[string]string{
			"selfieBase64": "Selfie capture is required.",
		})
	}

	latest, err := s.kycRepo.GetLatestByUserID(ctx, nil, userID)
	if err != nil {
		return LivenessResponse{}, problem.BadRequest("KYC_NOT_STARTED", "Please submit your identity details before liveness verification.")
	}
	var provRef string
	if latest.ProviderReference != nil {
		provRef = *latest.ProviderReference
	}

	liveRes, err := s.kyc.VerifyLiveness(ctx, domain.LivenessCheckRequest{
		UserID:            userID,
		RegionCode:        latest.RegionCode,
		SelfieBase64:      selfieBase64,
		ProviderReference: provRef,
	})
	if err != nil {
		return LivenessResponse{}, problem.ServiceUnavailable("KYC_PROVIDER_UNAVAILABLE", "Liveness verification service is temporarily unavailable.")
	}

	var failurePtr *string
	if liveRes.FailureReason != "" {
		failurePtr = &liveRes.FailureReason
	}

	var updated domain.KYCVerification
	err = s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		rec, err := s.kycRepo.UpdateLiveness(ctx, tx, latest.ID, liveRes.Passed, liveRes.LivenessReference, liveRes.Status, failurePtr)
		if err != nil {
			return problem.Internal(err)
		}
		if _, err := s.userRepo.UpdateKYCStatus(ctx, tx, userID, liveRes.Status); err != nil {
			return problem.Internal(err)
		}
		updated = rec
		s.audit.Record(ctx, tx, &userID, string(domain.RoleCustomer), "KYC_LIVENESS_PROCESSED", "KYC", rec.ID.String(), map[string]any{"passed": liveRes.Passed, "status": string(liveRes.Status)}, ip, ua)
		return nil
	})
	if err != nil {
		return LivenessResponse{}, err
	}

	if !updated.LivenessPassed {
		msg := "Biometric liveness check failed."
		if updated.FailureReason != nil {
			msg = *updated.FailureReason
		}
		return LivenessResponse{}, problem.Unprocessable("KYC_LIVENESS_FAILED", msg)
	}

	var salSummary *SalaryAccountSummary
	if updated.Status == domain.KYCApproved {
		sal, err := s.ProvisionSalaryAccount(ctx, userID)
		if err == nil {
			salSummary = &sal
		}
	}

	return LivenessResponse{
		KYC:           toKYCSummaryView(updated),
		SalaryAccount: salSummary,
	}, nil
}

func (s *OnboardingService) GetSalaryAccountView(ctx context.Context, userID uuid.UUID) (SalaryAccountViewResponse, error) {
	user, err := s.userRepo.GetByID(ctx, nil, userID)
	if err != nil {
		return SalaryAccountViewResponse{}, problem.NotFound("USER_NOT_FOUND", "User not found.")
	}
	sal, err := s.salaryRepo.GetByUserID(ctx, nil, userID)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return SalaryAccountViewResponse{Provisioned: false, KYCStatus: user.KYCStatus}, nil
		}
		return SalaryAccountViewResponse{}, problem.Internal(err)
	}
	view := toSalaryAccountSummary(sal, user.Timezone)
	return SalaryAccountViewResponse{
		Provisioned: sal.Status == domain.SalaryAccountActive,
		KYCStatus:   user.KYCStatus,
		Account:     &view,
	}, nil
}

// ProvisionSalaryAccount idempotently provisions a dedicated virtual salary account + USER_SALARY ledger account for an approved user.
func (s *OnboardingService) ProvisionSalaryAccount(ctx context.Context, userID uuid.UUID) (SalaryAccountSummary, error) {
	user, err := s.userRepo.GetByID(ctx, nil, userID)
	if err != nil {
		return SalaryAccountSummary{}, problem.NotFound("USER_NOT_FOUND", "User not found.")
	}
	if user.KYCStatus != domain.KYCApproved {
		return SalaryAccountSummary{}, problem.Forbidden("KYC_NOT_APPROVED", "Complete identity verification before provisioning a salary account.")
	}

	if existing, err := s.salaryRepo.GetByUserID(ctx, nil, userID); err == nil {
		_ = s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
			_, e := s.ledgerRepo.EnsureUserAccount(ctx, tx, userID, domain.LedgerUserSalary, existing.CurrencyCode)
			return e
		})
		return toSalaryAccountSummary(existing, user.Timezone), nil
	}

	phone := ""
	if user.PhoneNumber != nil {
		phone = *user.PhoneNumber
	}
	dva, err := s.payment.ProvisionVirtualAccount(ctx, userID, user.Email, user.FirstName, user.LastName, phone)
	if err != nil {
		return SalaryAccountSummary{}, err
	}

	var saved domain.SalaryAccount
	err = s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if existing, err := s.salaryRepo.GetByUserID(ctx, tx, userID); err == nil {
			saved = existing
			return nil
		}
		custCode := dva.ProviderCustomerCode
		acctID := dva.ProviderAccountID
		created, err := s.salaryRepo.Create(ctx, tx, domain.SalaryAccount{
			UserID:               userID,
			ProviderName:         dva.ProviderName,
			ProviderCustomerCode: &custCode,
			ProviderAccountID:    &acctID,
			BankName:             dva.BankName,
			AccountNumber:        dva.AccountNumber,
			AccountName:          dva.AccountName,
			CurrencyCode:         dva.CurrencyCode,
			Status:               domain.SalaryAccountActive,
		})
		if err != nil {
			return problem.Internal(err)
		}
		if _, err := s.ledgerRepo.EnsureUserAccount(ctx, tx, userID, domain.LedgerUserSalary, created.CurrencyCode); err != nil {
			return problem.Internal(err)
		}
		if _, err := s.ledgerRepo.EnsureUserAccount(ctx, tx, userID, domain.LedgerUserPendingPayout, created.CurrencyCode); err != nil {
			return problem.Internal(err)
		}
		saved = created
		s.audit.Record(ctx, tx, &userID, string(domain.RoleCustomer), "SALARY_ACCOUNT_PROVISIONED", "SALARY_ACCOUNT", created.ID.String(), map[string]any{"bank": created.BankName}, nil, nil)
		return nil
	})
	if err != nil {
		return SalaryAccountSummary{}, err
	}
	return toSalaryAccountSummary(saved, user.Timezone), nil
}

func (s *OnboardingService) UpdateSalarySchedule(ctx context.Context, userID uuid.UUID, employerName string, expectedSalaryMinor money.MinorUnits, expectedSalaryDay int16, ip, ua *string) (SalaryAccountViewResponse, error) {
	emp := strings.TrimSpace(employerName)
	fields := map[string]string{}
	if emp == "" || len(emp) > 150 {
		fields["employerName"] = "Employer name must be 1-150 characters."
	}
	if expectedSalaryMinor < 100 {
		fields["expectedSalaryMinor"] = "Expected salary must be at least ₦1.00 (100 kobo)."
	}
	if expectedSalaryDay < 1 || expectedSalaryDay > 31 {
		fields["expectedSalaryDay"] = "Expected salary day must be between 1 and 31."
	}
	if len(fields) > 0 {
		return SalaryAccountViewResponse{}, problem.Validation("Validation failed", fields)
	}

	user, err := s.userRepo.GetByID(ctx, nil, userID)
	if err != nil {
		return SalaryAccountViewResponse{}, problem.NotFound("USER_NOT_FOUND", "User not found.")
	}
	updated, err := s.salaryRepo.UpdateSchedule(ctx, nil, userID, emp, expectedSalaryMinor, expectedSalaryDay)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return SalaryAccountViewResponse{}, problem.Forbidden("SALARY_ACCOUNT_NOT_ACTIVE", "Active salary account is required.")
		}
		return SalaryAccountViewResponse{}, problem.Internal(err)
	}
	s.audit.Record(ctx, nil, &userID, string(domain.RoleCustomer), "SALARY_SCHEDULE_UPDATED", "SALARY_ACCOUNT", updated.ID.String(), map[string]any{"expectedDay": expectedSalaryDay}, ip, ua)
	view := toSalaryAccountSummary(updated, user.Timezone)
	return SalaryAccountViewResponse{
		Provisioned: updated.Status == domain.SalaryAccountActive,
		KYCStatus:   user.KYCStatus,
		Account:     &view,
	}, nil
}

func countryDefaults(country string) (currency, timezone string) {
	switch country {
	case "NG":
		return "NGN", "Africa/Lagos"
	case "GB":
		return "GBP", "Europe/London"
	case "GH":
		return "GHS", "Africa/Accra"
	case "KE":
		return "KES", "Africa/Nairobi"
	default:
		return "USD", "UTC"
	}
}

func normalizePhone(raw string) string {
	var digits strings.Builder
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		}
	}
	return "+" + digits.String()
}
