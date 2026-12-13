package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/httpserver"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/service"
)

type DestinationsHandler struct {
	svc *service.DestinationService
}

func NewDestinationsHandler(svc *service.DestinationService) *DestinationsHandler {
	return &DestinationsHandler{svc: svc}
}

func (h *DestinationsHandler) ListBanks(w http.ResponseWriter, r *http.Request) {
	country := r.URL.Query().Get("country")
	banks, err := h.svc.ListBanks(r.Context(), country)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, banks)
}

func (h *DestinationsHandler) ResolveBankAccount(w http.ResponseWriter, r *http.Request) {
	req, err := httpserver.DecodeJSON[struct {
		BankCode      string `json:"bankCode"`
		AccountNumber string `json:"accountNumber"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	res, err := h.svc.ResolveBankAccount(r.Context(), req.BankCode, req.AccountNumber)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *DestinationsHandler) ListWallets(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	wallets, err := h.svc.ListWallets(r.Context(), p.UserID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, wallets)
}

func (h *DestinationsHandler) CreateWallet(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	req, err := httpserver.DecodeJSON[struct {
		Name              string                `json:"name"`
		Category          domain.WalletCategory `json:"category"`
		Description       *string               `json:"description"`
		AccentColor       string                `json:"accentColor"`
		TargetAmountMinor *money.MinorUnits     `json:"targetAmountMinor"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	created, err := h.svc.CreateWallet(r.Context(), p.UserID, req.Name, req.Category, req.Description, req.AccentColor, req.TargetAmountMinor, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusCreated, created)
}

func (h *DestinationsHandler) GetWalletDetail(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	walletID, err := uuid.Parse(chi.URLParam(r, "walletId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid walletId."))
		return
	}
	detail, err := h.svc.GetWalletDetail(r.Context(), p.UserID, walletID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, detail)
}

func (h *DestinationsHandler) UpdateWallet(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	walletID, err := uuid.Parse(chi.URLParam(r, "walletId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid walletId."))
		return
	}
	req, err := httpserver.DecodeJSON[struct {
		Name              string                `json:"name"`
		Category          domain.WalletCategory `json:"category"`
		Description       *string               `json:"description"`
		AccentColor       string                `json:"accentColor"`
		TargetAmountMinor *money.MinorUnits     `json:"targetAmountMinor"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	updated, err := h.svc.UpdateWallet(r.Context(), p.UserID, walletID, req.Name, req.Category, req.Description, req.AccentColor, req.TargetAmountMinor, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, updated)
}

func (h *DestinationsHandler) DeleteWallet(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	walletID, err := uuid.Parse(chi.URLParam(r, "walletId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid walletId."))
		return
	}
	if err := h.svc.ArchiveWallet(r.Context(), p.UserID, walletID, clientIP(r), clientUserAgent(r)); err != nil {
		problem.Write(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *DestinationsHandler) ListAllWalletActivity(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	q := r.URL.Query()
	res, err := h.svc.ListWalletActivity(r.Context(), p.UserID, nil, q.Get("direction"), q.Get("search"), parseIntQuery(r, "page", 0), parseIntQuery(r, "size", 10))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *DestinationsHandler) ListSingleWalletActivity(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	walletID, err := uuid.Parse(chi.URLParam(r, "walletId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid walletId."))
		return
	}
	q := r.URL.Query()
	res, err := h.svc.ListWalletActivity(r.Context(), p.UserID, &walletID, q.Get("direction"), q.Get("search"), parseIntQuery(r, "page", 0), parseIntQuery(r, "size", 10))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *DestinationsHandler) MoveWalletToSalary(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	walletID, err := uuid.Parse(chi.URLParam(r, "walletId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid walletId."))
		return
	}
	req, err := httpserver.DecodeJSON[struct {
		AmountMinor    money.MinorUnits `json:"amountMinor"`
		IdempotencyKey string           `json:"idempotencyKey"`
		Description    string           `json:"description"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	res, err := h.svc.MoveToSalary(r.Context(), p.UserID, walletID, req.AmountMinor, req.IdempotencyKey, req.Description, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *DestinationsHandler) ListBeneficiaries(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	items, err := h.svc.ListBeneficiaries(r.Context(), p.UserID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, items)
}

func (h *DestinationsHandler) CreateBeneficiary(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	req, err := httpserver.DecodeJSON[struct {
		Name          string  `json:"name"`
		BankCode      string  `json:"bankCode"`
		AccountNumber string  `json:"accountNumber"`
		Category      string  `json:"category"`
		Narration     *string `json:"narration"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	created, err := h.svc.CreateBeneficiary(r.Context(), p.UserID, req.Name, req.BankCode, req.AccountNumber, req.Category, req.Narration, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusCreated, created)
}

func (h *DestinationsHandler) GetBeneficiaryDetail(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	benID, err := uuid.Parse(chi.URLParam(r, "beneficiaryId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid beneficiaryId."))
		return
	}
	detail, err := h.svc.GetBeneficiaryDetail(r.Context(), p.UserID, benID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, detail)
}

func (h *DestinationsHandler) UpdateBeneficiary(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	benID, err := uuid.Parse(chi.URLParam(r, "beneficiaryId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid beneficiaryId."))
		return
	}
	req, err := httpserver.DecodeJSON[struct {
		Name      *string                   `json:"name"`
		Category  *string                   `json:"category"`
		Narration *string                   `json:"narration"`
		Status    *domain.BeneficiaryStatus `json:"status"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	updated, err := h.svc.UpdateBeneficiary(r.Context(), p.UserID, benID, req.Name, req.Category, req.Narration, req.Status, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, updated)
}

func (h *DestinationsHandler) DeleteBeneficiary(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	benID, err := uuid.Parse(chi.URLParam(r, "beneficiaryId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid beneficiaryId."))
		return
	}
	if err := h.svc.DeleteBeneficiary(r.Context(), p.UserID, benID, clientIP(r), clientUserAgent(r)); err != nil {
		problem.Write(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *DestinationsHandler) ListBeneficiaryTransfers(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	benID, err := uuid.Parse(chi.URLParam(r, "beneficiaryId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid beneficiaryId."))
		return
	}
	page := parseIntQuery(r, "page", 0)
	size := parseIntQuery(r, "size", 10)
	items, total, err := h.svc.ListBeneficiaryTransfers(r.Context(), p.UserID, benID, page, size)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	totalPages := int((total + int64(size) - 1) / int64(size))
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{
		"items":      items,
		"page":       page,
		"size":       size,
		"totalItems": total,
		"totalPages": totalPages,
	})
}
