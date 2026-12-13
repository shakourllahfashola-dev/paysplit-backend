package service

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/config"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/db"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/security"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/repository/postgres"
)

const (
	otpExpiry      = 15 * time.Minute
	maxOTPAttempts = 5
)

type AuthService struct {
	cfg      config.Config
	txMgr    *db.TxManager
	userRepo *postgres.UserRepository
	tokRepo  *postgres.AuthTokenRepository
	jwtMgr   *security.JWTManager
	audit    *AuditService
	notif    *NotificationService
}

func NewAuthService(
	cfg config.Config,
	txMgr *db.TxManager,
	userRepo *postgres.UserRepository,
	tokRepo *postgres.AuthTokenRepository,
	jwtMgr *security.JWTManager,
	audit *AuditService,
	notif *NotificationService,
) *AuthService {
	return &AuthService{
		cfg:      cfg,
		txMgr:    txMgr,
		userRepo: userRepo,
		tokRepo:  tokRepo,
		jwtMgr:   jwtMgr,
		audit:    audit,
		notif:    notif,
	}
}

type UserProfileView struct {
	ID            uuid.UUID        `json:"id"`
	FirstName     string           `json:"firstName"`
	LastName      string           `json:"lastName"`
	Email         string           `json:"email"`
	PhoneNumber   *string          `json:"phoneNumber"`
	CountryCode   *string          `json:"countryCode"`
	CurrencyCode  string           `json:"currencyCode"`
	Timezone      string           `json:"timezone"`
	Role          domain.UserRole  `json:"role"`
	EmailVerified bool             `json:"emailVerified"`
	KYCStatus     domain.KYCStatus `json:"kycStatus"`
	CreatedAt     time.Time        `json:"createdAt"`
}

type RegisterInput struct {
	FirstName       string
	LastName        string
	Email           string
	Password        string
	ConfirmPassword string
	IPAddress       *string
	UserAgent       *string
}

type RegisterResponse struct {
	UserID        uuid.UUID `json:"userId"`
	Email         string    `json:"email"`
	EmailVerified bool      `json:"emailVerified"`
	Message       string    `json:"message"`
}

type AuthSessionResponse struct {
	AccessToken             string          `json:"accessToken"`
	RefreshToken            string          `json:"refreshToken"`
	AccessExpiresInSeconds  int64           `json:"accessExpiresInSeconds"`
	RefreshExpiresInSeconds int64           `json:"refreshExpiresInSeconds"`
	User                    UserProfileView `json:"user"`
}

func toUserProfileView(u domain.User) UserProfileView {
	return UserProfileView{
		ID:            u.ID,
		FirstName:     u.FirstName,
		LastName:      u.LastName,
		Email:         u.Email,
		PhoneNumber:   u.PhoneNumber,
		CountryCode:   u.CountryCode,
		CurrencyCode:  u.CurrencyCode,
		Timezone:      u.Timezone,
		Role:          u.Role,
		EmailVerified: u.EmailVerified,
		KYCStatus:     u.KYCStatus,
		CreatedAt:     u.CreatedAt,
	}
}

func (s *AuthService) SeedLocalAdmin(ctx context.Context) error {
	if !s.cfg.SeedAdminEnabled || s.cfg.SeedAdminEmail == "" || s.cfg.SeedAdminPassword == "" {
		return nil
	}
	_, err := s.userRepo.GetByEmail(ctx, nil, s.cfg.SeedAdminEmail)
	if err == nil {
		return nil
	}
	if !errors.Is(err, postgres.ErrNotFound) {
		return err
	}

	hash, err := security.HashPassword(s.cfg.SeedAdminPassword)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	_, err = s.userRepo.Create(ctx, nil, domain.User{
		Email:           strings.ToLower(s.cfg.SeedAdminEmail),
		PasswordHash:    hash,
		FirstName:       "PaySplit",
		LastName:        "Admin",
		Role:            domain.RoleAdmin,
		EmailVerified:   true,
		EmailVerifiedAt: &now,
		KYCStatus:       domain.KYCApproved,
		Active:          true,
		CurrencyCode:    "NGN",
		Timezone:        "Africa/Lagos",
	})
	if errors.Is(err, postgres.ErrEmailAlreadyExists) {
		return nil
	}
	return err
}

func (s *AuthService) RegisterCustomer(ctx context.Context, in RegisterInput) (RegisterResponse, error) {
	first := strings.TrimSpace(in.FirstName)
	last := strings.TrimSpace(in.LastName)
	email := strings.ToLower(strings.TrimSpace(in.Email))

	fields := map[string]string{}
	if first == "" || len(first) > 100 {
		fields["firstName"] = "First name is required (1-100 characters)."
	}
	if last == "" || len(last) > 100 {
		fields["lastName"] = "Last name is required (1-100 characters)."
	}
	if _, err := mail.ParseAddress(email); err != nil || len(email) > 255 {
		fields["email"] = "Enter a valid email address."
	}
	if err := security.ValidatePasswordPolicy(in.Password); err != nil {
		fields["password"] = err.Error()
	}
	if len(fields) > 0 {
		return RegisterResponse{}, problem.Validation("Validation failed", fields)
	}
	if in.Password != in.ConfirmPassword {
		return RegisterResponse{}, problem.BadRequest("PASSWORD_MISMATCH", "Password and confirm password do not match.")
	}

	hash, err := security.HashPassword(in.Password)
	if err != nil {
		return RegisterResponse{}, problem.Internal(err)
	}
	otp, err := security.GenerateNumericOTP(6)
	if err != nil {
		return RegisterResponse{}, problem.Internal(err)
	}

	var created domain.User
	err = s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		u, err := s.userRepo.Create(ctx, tx, domain.User{
			Email:         email,
			PasswordHash:  hash,
			FirstName:     first,
			LastName:      last,
			Role:          domain.RoleCustomer,
			EmailVerified: false,
			KYCStatus:     domain.KYCNotStarted,
			Active:        true,
			CurrencyCode:  "NGN",
			Timezone:      "Africa/Lagos",
		})
		if err != nil {
			if errors.Is(err, postgres.ErrEmailAlreadyExists) {
				return problem.Conflict("EMAIL_ALREADY_EXISTS", "An account with that email already exists.")
			}
			return problem.Internal(err)
		}
		if err := s.tokRepo.ReplaceEmailOTP(ctx, tx, u.ID, security.SHA256Hex(otp), time.Now().UTC().Add(otpExpiry)); err != nil {
			return problem.Internal(err)
		}
		created = u
		s.audit.Record(ctx, tx, &u.ID, string(domain.RoleCustomer), "USER_REGISTERED", "USER", u.ID.String(), nil, in.IPAddress, in.UserAgent)
		return nil
	})
	if err != nil {
		return RegisterResponse{}, err
	}

	s.notif.SendVerificationCode(ctx, created.Email, created.FirstName, otp)
	return RegisterResponse{
		UserID:        created.ID,
		Email:         created.Email,
		EmailVerified: false,
		Message:       "Account created. Please verify the 6-digit code sent to your email.",
	}, nil
}

func (s *AuthService) VerifyEmail(ctx context.Context, email, code string, ip, ua *string) (AuthSessionResponse, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	code = strings.TrimSpace(code)
	if email == "" || len(code) != 6 {
		return AuthSessionResponse{}, problem.Validation("Validation failed", map[string]string{
			"code": "Enter the 6-digit verification code.",
		})
	}

	var session AuthSessionResponse
	err := s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		user, err := s.userRepo.GetByEmail(ctx, tx, email)
		if err != nil {
			return problem.BadRequest("INVALID_VERIFICATION_CODE", "Invalid or expired verification code.")
		}
		if user.Role != domain.RoleCustomer || !user.Active {
			return problem.BadRequest("INVALID_VERIFICATION_CODE", "Invalid or expired verification code.")
		}
		tok, err := s.tokRepo.GetLatestActiveEmailOTP(ctx, tx, user.ID)
		if err != nil {
			return problem.BadRequest("INVALID_VERIFICATION_CODE", "Invalid or expired verification code.")
		}
		if time.Now().UTC().After(tok.ExpiresAt) || tok.Attempts >= maxOTPAttempts {
			return problem.BadRequest("VERIFICATION_CODE_EXPIRED", "Verification code has expired or exceeded attempts. Please request a new code.")
		}
		if !security.ConstantTimeEqual(security.SHA256Hex(code), tok.CodeHash) {
			_ = s.tokRepo.IncrementEmailOTPAttempts(ctx, tx, tok.ID)
			return problem.BadRequest("INVALID_VERIFICATION_CODE", "Invalid or expired verification code.")
		}
		if err := s.tokRepo.MarkEmailOTPUsed(ctx, tx, tok.ID); err != nil {
			return problem.Internal(err)
		}
		verifiedUser, err := s.userRepo.MarkEmailVerified(ctx, tx, user.ID)
		if err != nil {
			return problem.Internal(err)
		}
		issued, err := s.issueSessionInTx(ctx, tx, verifiedUser, false, ip, ua)
		if err != nil {
			return err
		}
		session = issued
		s.audit.Record(ctx, tx, &verifiedUser.ID, string(verifiedUser.Role), "EMAIL_VERIFIED", "USER", verifiedUser.ID.String(), nil, ip, ua)
		return nil
	})
	if err != nil {
		return AuthSessionResponse{}, err
	}
	return session, nil
}

func (s *AuthService) ResendVerification(ctx context.Context, email string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return nil
	}
	user, err := s.userRepo.GetByEmail(ctx, nil, email)
	if err != nil || user.Role != domain.RoleCustomer || user.EmailVerified || !user.Active {
		// Anti-enumeration: always return nil -> generic 200 OK.
		return nil
	}
	otp, err := security.GenerateNumericOTP(6)
	if err != nil {
		return problem.Internal(err)
	}
	if err := s.tokRepo.ReplaceEmailOTP(ctx, nil, user.ID, security.SHA256Hex(otp), time.Now().UTC().Add(otpExpiry)); err != nil {
		return problem.Internal(err)
	}
	s.notif.SendVerificationCode(ctx, user.Email, user.FirstName, otp)
	return nil
}

func (s *AuthService) Login(ctx context.Context, expectedRole domain.UserRole, email, password string, rememberMe bool, ip, ua *string) (AuthSessionResponse, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || password == "" {
		return AuthSessionResponse{}, problem.Unauthorized("INVALID_CREDENTIALS", "Invalid email or password.")
	}

	user, err := s.userRepo.GetByEmail(ctx, nil, email)
	if err != nil || user.Role != expectedRole || !user.Active || !security.VerifyPassword(password, user.PasswordHash) {
		return AuthSessionResponse{}, problem.Unauthorized("INVALID_CREDENTIALS", "Invalid email or password.")
	}
	if expectedRole == domain.RoleCustomer && !user.EmailVerified {
		return AuthSessionResponse{}, problem.Forbidden("EMAIL_NOT_VERIFIED", "Please verify your email address before signing in.")
	}

	var session AuthSessionResponse
	err = s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		issued, err := s.issueSessionInTx(ctx, tx, user, rememberMe, ip, ua)
		if err != nil {
			return err
		}
		session = issued
		s.audit.Record(ctx, tx, &user.ID, string(user.Role), "USER_LOGIN", "USER", user.ID.String(), nil, ip, ua)
		return nil
	})
	return session, err
}

func (s *AuthService) Refresh(ctx context.Context, expectedRole domain.UserRole, rawToken string, ip, ua *string) (AuthSessionResponse, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return AuthSessionResponse{}, problem.Unauthorized("INVALID_REFRESH_TOKEN", "Refresh token is required.")
	}
	tokenHash := security.SHA256Hex(rawToken)

	var session AuthSessionResponse
	err := s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		existing, err := s.tokRepo.GetRefreshTokenByHashForUpdate(ctx, tx, tokenHash)
		if err != nil {
			return problem.Unauthorized("INVALID_REFRESH_TOKEN", "Session expired. Please sign in again.")
		}
		if existing.RevokedAt != nil {
			// Reuse detected: revoke entire family immediately.
			_ = s.tokRepo.RevokeRefreshTokenFamily(ctx, tx, existing.FamilyID)
			s.audit.Record(ctx, tx, &existing.UserID, string(expectedRole), "TOKEN_REFRESH_REUSE_DETECTED", "REFRESH_TOKEN_FAMILY", existing.FamilyID.String(), nil, ip, ua)
			return problem.Unauthorized("INVALID_REFRESH_TOKEN", "Session was revoked for security. Please sign in again.")
		}
		if time.Now().UTC().After(existing.ExpiresAt) {
			return problem.Unauthorized("INVALID_REFRESH_TOKEN", "Session expired. Please sign in again.")
		}

		user, err := s.userRepo.GetByID(ctx, tx, existing.UserID)
		if err != nil || user.Role != expectedRole || !user.Active {
			return problem.Unauthorized("INVALID_REFRESH_TOKEN", "Account is unavailable. Please sign in again.")
		}

		newRaw, err := security.GenerateOpaqueToken(32)
		if err != nil {
			return problem.Internal(err)
		}
		ttl := s.cfg.RefreshTokenTTL
		if existing.RememberMe {
			ttl = s.cfg.RememberMeTTL
		}

		newRec, err := s.tokRepo.CreateRefreshToken(ctx, tx, domain.RefreshToken{
			UserID:     user.ID,
			FamilyID:   existing.FamilyID,
			TokenHash:  security.SHA256Hex(newRaw),
			RememberMe: existing.RememberMe,
			ExpiresAt:  time.Now().UTC().Add(ttl),
			UserAgent:  ua,
			IPAddress:  ip,
		})
		if err != nil {
			return problem.Internal(err)
		}
		if err := s.tokRepo.RotateRefreshToken(ctx, tx, existing.ID, newRec.ID); err != nil {
			return problem.Internal(err)
		}

		access, err := s.jwtMgr.IssueAccessToken(user.ID, user.Email, string(user.Role), user.EmailVerified, string(user.KYCStatus))
		if err != nil {
			return problem.Internal(err)
		}

		session = AuthSessionResponse{
			AccessToken:             access,
			RefreshToken:            newRaw,
			AccessExpiresInSeconds:  int64(s.cfg.AccessTokenTTL.Seconds()),
			RefreshExpiresInSeconds: int64(ttl.Seconds()),
			User:                    toUserProfileView(user),
		}
		return nil
	})
	return session, err
}

func (s *AuthService) Logout(ctx context.Context, rawToken string) error {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil
	}
	return s.tokRepo.RevokeRefreshTokenByHash(ctx, nil, security.SHA256Hex(rawToken))
}

func (s *AuthService) ForgotPassword(ctx context.Context, expectedRole domain.UserRole, email string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return nil
	}
	user, err := s.userRepo.GetByEmail(ctx, nil, email)
	if err != nil || user.Role != expectedRole || !user.Active {
		return nil
	}
	otp, err := security.GenerateNumericOTP(6)
	if err != nil {
		return problem.Internal(err)
	}
	if err := s.tokRepo.ReplacePasswordResetOTP(ctx, nil, user.ID, security.SHA256Hex(otp), time.Now().UTC().Add(otpExpiry)); err != nil {
		return problem.Internal(err)
	}
	s.notif.SendPasswordResetCode(ctx, user.Email, user.FirstName, otp)
	return nil
}

func (s *AuthService) ResetPassword(ctx context.Context, expectedRole domain.UserRole, email, code, newPassword, confirmPassword string, ip, ua *string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	code = strings.TrimSpace(code)

	if err := security.ValidatePasswordPolicy(newPassword); err != nil {
		return problem.Validation("Validation failed", map[string]string{"newPassword": err.Error()})
	}
	if newPassword != confirmPassword {
		return problem.BadRequest("PASSWORD_MISMATCH", "Passwords do not match.")
	}

	return s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		user, err := s.userRepo.GetByEmail(ctx, tx, email)
		if err != nil || user.Role != expectedRole || !user.Active {
			return problem.BadRequest("INVALID_RESET_CODE", "Invalid or expired reset code.")
		}
		tok, err := s.tokRepo.GetLatestActivePasswordResetOTP(ctx, tx, user.ID)
		if err != nil {
			return problem.BadRequest("INVALID_RESET_CODE", "Invalid or expired reset code.")
		}
		if time.Now().UTC().After(tok.ExpiresAt) || tok.Attempts >= maxOTPAttempts {
			return problem.BadRequest("RESET_CODE_EXPIRED", "Reset code expired or exceeded attempts.")
		}
		if !security.ConstantTimeEqual(security.SHA256Hex(code), tok.CodeHash) {
			_ = s.tokRepo.IncrementPasswordResetOTPAttempts(ctx, tx, tok.ID)
			return problem.BadRequest("INVALID_RESET_CODE", "Invalid or expired reset code.")
		}
		if err := s.tokRepo.MarkPasswordResetOTPUsed(ctx, tx, tok.ID); err != nil {
			return problem.Internal(err)
		}
		hash, err := security.HashPassword(newPassword)
		if err != nil {
			return problem.Internal(err)
		}
		if err := s.userRepo.UpdatePasswordHash(ctx, tx, user.ID, hash); err != nil {
			return problem.Internal(err)
		}
		if err := s.tokRepo.RevokeAllUserRefreshTokens(ctx, tx, user.ID); err != nil {
			return problem.Internal(err)
		}
		s.audit.Record(ctx, tx, &user.ID, string(user.Role), "PASSWORD_RESET", "USER", user.ID.String(), nil, ip, ua)
		return nil
	})
}

func (s *AuthService) ChangePassword(ctx context.Context, userID uuid.UUID, currentPassword, newPassword string, ip, ua *string) error {
	if err := security.ValidatePasswordPolicy(newPassword); err != nil {
		return problem.Validation("Validation failed", map[string]string{"newPassword": err.Error()})
	}

	return s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		user, err := s.userRepo.GetByID(ctx, tx, userID)
		if err != nil {
			return problem.NotFound("USER_NOT_FOUND", "User not found.")
		}
		if !security.VerifyPassword(currentPassword, user.PasswordHash) {
			return problem.BadRequest("INVALID_CURRENT_PASSWORD", "Current password is incorrect.")
		}
		hash, err := security.HashPassword(newPassword)
		if err != nil {
			return problem.Internal(err)
		}
		if err := s.userRepo.UpdatePasswordHash(ctx, tx, userID, hash); err != nil {
			return problem.Internal(err)
		}
		if err := s.tokRepo.RevokeAllUserRefreshTokens(ctx, tx, userID); err != nil {
			return problem.Internal(err)
		}
		s.audit.Record(ctx, tx, &userID, string(user.Role), "PASSWORD_CHANGED", "USER", userID.String(), nil, ip, ua)
		return nil
	})
}

func (s *AuthService) GetMe(ctx context.Context, expectedRole domain.UserRole, userID uuid.UUID) (UserProfileView, error) {
	user, err := s.userRepo.GetByID(ctx, nil, userID)
	if err != nil || user.Role != expectedRole || !user.Active {
		return UserProfileView{}, problem.Unauthorized("UNAUTHORIZED", "Session is no longer valid.")
	}
	return toUserProfileView(user), nil
}

func (s *AuthService) UpdateProfile(ctx context.Context, userID uuid.UUID, firstName, lastName string, phoneNumber *string, timezone string, ip, ua *string) (domain.User, error) {
	first := strings.TrimSpace(firstName)
	last := strings.TrimSpace(lastName)
	tz := strings.TrimSpace(timezone)

	fields := map[string]string{}
	if len(first) < 2 || len(first) > 100 {
		fields["firstName"] = "First name must be 2-100 characters."
	}
	if len(last) < 2 || len(last) > 100 {
		fields["lastName"] = "Last name must be 2-100 characters."
	}
	if phoneNumber != nil && len(strings.TrimSpace(*phoneNumber)) > 32 {
		fields["phoneNumber"] = "Phone number must be at most 32 characters."
	}
	if len(fields) > 0 {
		return domain.User{}, problem.Validation("Validation failed", fields)
	}
	if tz == "" {
		tz = "Africa/Lagos"
	}
	if _, err := time.LoadLocation(tz); err != nil || len(tz) > 64 {
		return domain.User{}, problem.BadRequest("INVALID_TIMEZONE", "Timezone must be a valid IANA timezone identifier.")
	}

	var trimmedPhone *string
	if phoneNumber != nil && strings.TrimSpace(*phoneNumber) != "" {
		p := strings.TrimSpace(*phoneNumber)
		trimmedPhone = &p
	}

	u, err := s.userRepo.UpdateProfile(ctx, nil, userID, first, last, trimmedPhone, tz)
	if err != nil {
		return domain.User{}, problem.Internal(err)
	}
	s.audit.Record(ctx, nil, &userID, string(u.Role), "PROFILE_UPDATED", "USER", userID.String(), nil, ip, ua)
	return u, nil
}

func (s *AuthService) issueSessionInTx(ctx context.Context, tx pgx.Tx, user domain.User, rememberMe bool, ip, ua *string) (AuthSessionResponse, error) {
	rawRefresh, err := security.GenerateOpaqueToken(32)
	if err != nil {
		return AuthSessionResponse{}, problem.Internal(err)
	}
	ttl := s.cfg.RefreshTokenTTL
	if rememberMe {
		ttl = s.cfg.RememberMeTTL
	}
	if _, err := s.tokRepo.CreateRefreshToken(ctx, tx, domain.RefreshToken{
		UserID:     user.ID,
		FamilyID:   uuid.New(),
		TokenHash:  security.SHA256Hex(rawRefresh),
		RememberMe: rememberMe,
		ExpiresAt:  time.Now().UTC().Add(ttl),
		UserAgent:  ua,
		IPAddress:  ip,
	}); err != nil {
		return AuthSessionResponse{}, problem.Internal(err)
	}
	access, err := s.jwtMgr.IssueAccessToken(user.ID, user.Email, string(user.Role), user.EmailVerified, string(user.KYCStatus))
	if err != nil {
		return AuthSessionResponse{}, problem.Internal(err)
	}
	return AuthSessionResponse{
		AccessToken:             access,
		RefreshToken:            rawRefresh,
		AccessExpiresInSeconds:  int64(s.cfg.AccessTokenTTL.Seconds()),
		RefreshExpiresInSeconds: int64(ttl.Seconds()),
		User:                    toUserProfileView(user),
	}, nil
}
