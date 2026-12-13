package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/httpserver"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/service"
)

type AdminHandler struct {
	adminSvc *service.AdminService
	authSvc  *service.AuthService
}

func NewAdminHandler(adminSvc *service.AdminService, authSvc *service.AuthService) *AdminHandler {
	return &AdminHandler{adminSvc: adminSvc, authSvc: authSvc}
}

func (h *AdminHandler) GetOverview(w http.ResponseWriter, r *http.Request) {
	res, err := h.adminSvc.GetOverview(r.Context())
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *AdminHandler) ListUsers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	res, err := h.adminSvc.ListUsers(r.Context(), q.Get("search"), q.Get("kycStatus"), q.Get("accountStatus"), parseIntQuery(r, "page", 0), parseIntQuery(r, "size", 10))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *AdminHandler) GetUserDetail(w http.ResponseWriter, r *http.Request) {
	uid, err := uuid.Parse(chi.URLParam(r, "userId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid userId."))
		return
	}
	res, err := h.adminSvc.GetUserDetail(r.Context(), uid)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *AdminHandler) UpdateUserStatus(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	uid, err := uuid.Parse(chi.URLParam(r, "userId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid userId."))
		return
	}
	req, err := httpserver.DecodeJSON[struct {
		Active bool   `json:"active"`
		Reason string `json:"reason"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	res, err := h.adminSvc.UpdateUserActiveStatus(r.Context(), p.UserID, uid, req.Active, req.Reason, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *AdminHandler) ReviewKYC(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	uid, err := uuid.Parse(chi.URLParam(r, "userId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid userId."))
		return
	}
	req, err := httpserver.DecodeJSON[struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	res, err := h.adminSvc.ReviewUserKYC(r.Context(), p.UserID, uid, req.Decision, req.Reason, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *AdminHandler) ListPayIns(w http.ResponseWriter, r *http.Request) {
	res, err := h.adminSvc.ListTestPayIns(r.Context(), parseIntQuery(r, "page", 0), parseIntQuery(r, "size", 10))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *AdminHandler) SimulatePayIn(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	req, err := httpserver.DecodeJSON[struct {
		UserID           uuid.UUID        `json:"userId"`
		AmountMinor      money.MinorUnits `json:"amountMinor"`
		SenderName       string           `json:"senderName"`
		TriggerAutoSplit *bool            `json:"triggerAutoSplit"`
		Notes            *string          `json:"notes"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	trigger := true
	if req.TriggerAutoSplit != nil {
		trigger = *req.TriggerAutoSplit
	}
	res, err := h.adminSvc.SimulateSalaryPayIn(
		r.Context(),
		p.UserID,
		req.UserID,
		r.Header.Get("Idempotency-Key"),
		req.AmountMinor,
		req.SenderName,
		trigger,
		req.Notes,
		clientIP(r),
		clientUserAgent(r),
	)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *AdminHandler) ListTransactions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	res, err := h.adminSvc.ListGlobalTransactions(r.Context(), q.Get("type"), q.Get("status"), q.Get("search"), parseIntQuery(r, "page", 0), parseIntQuery(r, "size", 15))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *AdminHandler) ListAuditLogs(w http.ResponseWriter, r *http.Request) {
	res, err := h.adminSvc.ListAuditLogs(r.Context(), r.URL.Query().Get("search"), parseIntQuery(r, "page", 0), parseIntQuery(r, "size", 15))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *AdminHandler) GetSystemStatus(w http.ResponseWriter, r *http.Request) {
	res, err := h.adminSvc.GetSystemStatus(r.Context())
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *AdminHandler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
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
	updated, err := h.authSvc.UpdateProfile(r.Context(), p.UserID, req.FirstName, req.LastName, req.PhoneNumber, req.Timezone, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{
		"id":            updated.ID,
		"email":         updated.Email,
		"firstName":     updated.FirstName,
		"lastName":      updated.LastName,
		"phoneNumber":   updated.PhoneNumber,
		"countryCode":   updated.CountryCode,
		"currencyCode":  updated.CurrencyCode,
		"timezone":      updated.Timezone,
		"kycStatus":     updated.KYCStatus,
		"emailVerified": updated.EmailVerified,
		"createdAt":     updated.CreatedAt,
	})
}

func (h *AdminHandler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	req, err := httpserver.DecodeJSON[struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	if err := h.authSvc.ChangePassword(r.Context(), p.UserID, req.CurrentPassword, req.NewPassword, clientIP(r), clientUserAgent(r)); err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]string{"message": "Password changed successfully."})
}
