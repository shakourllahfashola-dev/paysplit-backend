package handler

import (
	"net/http"
	"strings"

	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/httpserver"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/ratelimit"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/service"
)

type AuthHandler struct {
	auth         *service.AuthService
	onboarding   *service.OnboardingService
	txSvc        *service.TransactionService
	regLimiter   *ratelimit.KeyedLimiter
	verLimiter   *ratelimit.KeyedLimiter
	resLimiter   *ratelimit.KeyedLimiter
	loginLimiter *ratelimit.KeyedLimiter
	forgotLim    *ratelimit.KeyedLimiter
	resetLim     *ratelimit.KeyedLimiter
}

func NewAuthHandler(
	auth *service.AuthService,
	onboarding *service.OnboardingService,
	txSvc *service.TransactionService,
	regLimiter, verLimiter, resLimiter, loginLimiter, forgotLim, resetLim *ratelimit.KeyedLimiter,
) *AuthHandler {
	return &AuthHandler{
		auth:         auth,
		onboarding:   onboarding,
		txSvc:        txSvc,
		regLimiter:   regLimiter,
		verLimiter:   verLimiter,
		resLimiter:   resLimiter,
		loginLimiter: loginLimiter,
		forgotLim:    forgotLim,
		resetLim:     resetLim,
	}
}

func (h *AuthHandler) Register(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	ipKey := "unknown"
	if ip != nil {
		ipKey = *ip
	}
	if !checkRateLimit(w, r, h.regLimiter, "register:"+ipKey) {
		return
	}

	var req struct {
		FirstName       string `json:"firstName"`
		LastName        string `json:"lastName"`
		Email           string `json:"email"`
		Password        string `json:"password"`
		ConfirmPassword string `json:"confirmPassword"`
	}
	req, err := httpserver.DecodeJSON[struct {
		FirstName       string `json:"firstName"`
		LastName        string `json:"lastName"`
		Email           string `json:"email"`
		Password        string `json:"password"`
		ConfirmPassword string `json:"confirmPassword"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}

	resp, err := h.auth.RegisterCustomer(r.Context(), service.RegisterInput{
		FirstName:       req.FirstName,
		LastName:        req.LastName,
		Email:           req.Email,
		Password:        req.Password,
		ConfirmPassword: req.ConfirmPassword,
		IPAddress:       ip,
		UserAgent:       clientUserAgent(r),
	})
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusCreated, resp)
}

func (h *AuthHandler) VerifyEmail(w http.ResponseWriter, r *http.Request) {
	req, err := httpserver.DecodeJSON[struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	if !checkRateLimit(w, r, h.verLimiter, "verify:"+strings.ToLower(strings.TrimSpace(req.Email))) {
		return
	}
	sess, err := h.auth.VerifyEmail(r.Context(), req.Email, req.Code, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, sess)
}

func (h *AuthHandler) ResendVerification(w http.ResponseWriter, r *http.Request) {
	req, err := httpserver.DecodeJSON[struct {
		Email string `json:"email"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	if !checkRateLimit(w, r, h.resLimiter, "resend:"+strings.ToLower(strings.TrimSpace(req.Email))) {
		return
	}
	if err := h.auth.ResendVerification(r.Context(), req.Email); err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]string{
		"message": "If an unverified account exists for that email, a new verification code has been sent.",
	})
}

func (h *AuthHandler) Login(expectedRole domain.UserRole) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req, err := httpserver.DecodeJSON[struct {
			Email      string `json:"email"`
			Password   string `json:"password"`
			RememberMe bool   `json:"rememberMe"`
		}](w, r)
		if err != nil {
			problem.Write(w, r, err)
			return
		}
		key := "login:" + string(expectedRole) + ":" + strings.ToLower(strings.TrimSpace(req.Email))
		if !checkRateLimit(w, r, h.loginLimiter, key) {
			return
		}
		sess, err := h.auth.Login(r.Context(), expectedRole, req.Email, req.Password, req.RememberMe, clientIP(r), clientUserAgent(r))
		if err != nil {
			problem.Write(w, r, err)
			return
		}
		httpserver.WriteJSON(w, http.StatusOK, sess)
	}
}

func (h *AuthHandler) Refresh(expectedRole domain.UserRole) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req, err := httpserver.DecodeJSON[struct {
			RefreshToken string `json:"refreshToken"`
		}](w, r)
		if err != nil {
			problem.Write(w, r, err)
			return
		}
		sess, err := h.auth.Refresh(r.Context(), expectedRole, req.RefreshToken, clientIP(r), clientUserAgent(r))
		if err != nil {
			problem.Write(w, r, err)
			return
		}
		httpserver.WriteJSON(w, http.StatusOK, sess)
	}
}

func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	var refreshToken string
	if r.ContentLength > 0 {
		if req, err := httpserver.DecodeJSON[struct {
			RefreshToken string `json:"refreshToken"`
		}](w, r); err == nil {
			refreshToken = req.RefreshToken
		}
	}
	_ = h.auth.Logout(r.Context(), refreshToken)
	httpserver.WriteJSON(w, http.StatusOK, map[string]string{"message": "Signed out successfully."})
}

func (h *AuthHandler) ForgotPassword(expectedRole domain.UserRole) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req, err := httpserver.DecodeJSON[struct {
			Email string `json:"email"`
		}](w, r)
		if err != nil {
			problem.Write(w, r, err)
			return
		}
		key := "forgot:" + string(expectedRole) + ":" + strings.ToLower(strings.TrimSpace(req.Email))
		if !checkRateLimit(w, r, h.forgotLim, key) {
			return
		}
		if err := h.auth.ForgotPassword(r.Context(), expectedRole, req.Email); err != nil {
			problem.Write(w, r, err)
			return
		}
		httpserver.WriteJSON(w, http.StatusOK, map[string]string{
			"message": "If an account matches that email, a password reset code has been sent.",
		})
	}
}

func (h *AuthHandler) ResetPassword(expectedRole domain.UserRole) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req, err := httpserver.DecodeJSON[struct {
			Email           string `json:"email"`
			Code            string `json:"code"`
			NewPassword     string `json:"newPassword"`
			ConfirmPassword string `json:"confirmPassword"`
		}](w, r)
		if err != nil {
			problem.Write(w, r, err)
			return
		}
		key := "reset:" + string(expectedRole) + ":" + strings.ToLower(strings.TrimSpace(req.Email))
		if !checkRateLimit(w, r, h.resetLim, key) {
			return
		}
		if err := h.auth.ResetPassword(r.Context(), expectedRole, req.Email, req.Code, req.NewPassword, req.ConfirmPassword, clientIP(r), clientUserAgent(r)); err != nil {
			problem.Write(w, r, err)
			return
		}
		httpserver.WriteJSON(w, http.StatusOK, map[string]string{"message": "Password reset successfully. Please sign in."})
	}
}

func (h *AuthHandler) Me(expectedRole domain.UserRole) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		profile, err := h.auth.GetMe(r.Context(), expectedRole, p.UserID)
		if err != nil {
			problem.Write(w, r, err)
			return
		}
		httpserver.WriteJSON(w, http.StatusOK, profile)
	}
}

func (h *AuthHandler) GetProfile(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	profile, err := h.auth.GetMe(r.Context(), p.Role, p.UserID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	salView, _ := h.onboarding.GetSalaryAccountView(r.Context(), p.UserID)
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{
		"id":            profile.ID,
		"email":         profile.Email,
		"firstName":     profile.FirstName,
		"lastName":      profile.LastName,
		"phoneNumber":   profile.PhoneNumber,
		"countryCode":   profile.CountryCode,
		"currencyCode":  profile.CurrencyCode,
		"timezone":      profile.Timezone,
		"kycStatus":     profile.KYCStatus,
		"emailVerified": profile.EmailVerified,
		"salaryAccount": salView.Account,
		"createdAt":     profile.CreatedAt,
	})
}

func (h *AuthHandler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	req, err := httpserver.DecodeJSON[struct {
		FirstName   string  `json:"firstName"`
		LastName    string  `json:"lastName"`
		PhoneNumber *string `json:"phoneNumber"`
		Timezone    string  `json:"timezone"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	if _, err := h.auth.UpdateProfile(r.Context(), p.UserID, req.FirstName, req.LastName, req.PhoneNumber, req.Timezone, clientIP(r), clientUserAgent(r)); err != nil {
		problem.Write(w, r, err)
		return
	}
	h.GetProfile(w, r)
}

func (h *AuthHandler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	req, err := httpserver.DecodeJSON[struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	if err := h.auth.ChangePassword(r.Context(), p.UserID, req.CurrentPassword, req.NewPassword, clientIP(r), clientUserAgent(r)); err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]string{"message": "Password changed successfully."})
}

func (h *AuthHandler) ExportUserData(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	data, err := h.txSvc.ExportUserData(r.Context(), p.UserID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="paysplit-user-data.json"`)
	httpserver.WriteJSON(w, http.StatusOK, data)
}
