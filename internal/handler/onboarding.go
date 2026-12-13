package handler

import (
	"net/http"

	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/httpserver"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/service"
)

type OnboardingHandler struct {
	svc *service.OnboardingService
}

func NewOnboardingHandler(svc *service.OnboardingService) *OnboardingHandler {
	return &OnboardingHandler{svc: svc}
}

func (h *OnboardingHandler) GetOnboardingStatus(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	res, err := h.svc.GetStatus(r.Context(), p.UserID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *OnboardingHandler) UpdateOnboardingProfile(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	req, err := httpserver.DecodeJSON[struct {
		CountryCode  string `json:"countryCode"`
		PhoneNumber  string `json:"phoneNumber"`
		CurrencyCode string `json:"currencyCode"`
		Timezone     string `json:"timezone"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	res, err := h.svc.UpdateProfile(r.Context(), p.UserID, req.CountryCode, req.PhoneNumber, req.CurrencyCode, req.Timezone, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *OnboardingHandler) GetKYCStatus(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	res, err := h.svc.GetStatus(r.Context(), p.UserID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	if res.LatestKYC == nil {
		httpserver.WriteJSON(w, http.StatusOK, map[string]any{"status": res.KYCStatus})
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res.LatestKYC)
}

func (h *OnboardingHandler) VerifyIdentity(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	req, err := httpserver.DecodeJSON[struct {
		RegionCode string           `json:"regionCode"`
		IDType     domain.KYCIdType `json:"idType"`
		IDValue    string           `json:"idValue"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	res, err := h.svc.VerifyIdentity(r.Context(), p.UserID, req.RegionCode, req.IDType, req.IDValue, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *OnboardingHandler) VerifyLiveness(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	req, err := httpserver.DecodeJSON[struct {
		SelfieBase64 string `json:"selfieBase64"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	res, err := h.svc.VerifyLiveness(r.Context(), p.UserID, req.SelfieBase64, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *OnboardingHandler) GetSalaryAccount(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	res, err := h.svc.GetSalaryAccountView(r.Context(), p.UserID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *OnboardingHandler) ProvisionSalaryAccount(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	res, err := h.svc.ProvisionSalaryAccount(r.Context(), p.UserID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *OnboardingHandler) UpdateSalarySchedule(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	req, err := httpserver.DecodeJSON[struct {
		EmployerName        string           `json:"employerName"`
		ExpectedSalaryMinor money.MinorUnits `json:"expectedSalaryMinor"`
		ExpectedSalaryDay   int16            `json:"expectedSalaryDay"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	res, err := h.svc.UpdateSalarySchedule(r.Context(), p.UserID, req.EmployerName, req.ExpectedSalaryMinor, req.ExpectedSalaryDay, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}
