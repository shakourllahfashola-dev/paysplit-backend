package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/httpserver"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/ratelimit"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/service"
)

type SplitsHandler struct {
	ruleSvc      *service.SplitRuleService
	engine       *service.SplitEngine
	runNowLim    *ratelimit.KeyedLimiter
}

func NewSplitsHandler(ruleSvc *service.SplitRuleService, engine *service.SplitEngine, runNowLim *ratelimit.KeyedLimiter) *SplitsHandler {
	return &SplitsHandler{ruleSvc: ruleSvc, engine: engine, runNowLim: runNowLim}
}

func (h *SplitsHandler) GetOverview(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	q := r.URL.Query()
	res, err := h.ruleSvc.GetOverview(r.Context(), p.UserID, q.Get("status"), q.Get("search"))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *SplitsHandler) CreateRule(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	req, err := httpserver.DecodeJSON[struct {
		Name             string                  `json:"name"`
		DestinationType  domain.DestinationType  `json:"destinationType"`
		DestinationID    uuid.UUID               `json:"destinationId"`
		AllocationType   domain.AllocationType   `json:"allocationType"`
		FixedAmountMinor *money.MinorUnits       `json:"fixedAmountMinor"`
		PercentageBPS    *money.BasisPoints      `json:"percentageBps"`
		Priority         int16                   `json:"priority"`
		Status           *domain.SplitRuleStatus `json:"status"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	res, err := h.ruleSvc.CreateRule(r.Context(), p.UserID, service.CreateSplitRuleInput{
		Name:             req.Name,
		DestinationType:  req.DestinationType,
		DestinationID:    req.DestinationID,
		AllocationType:   req.AllocationType,
		FixedAmountMinor: req.FixedAmountMinor,
		PercentageBPS:    req.PercentageBPS,
		Priority:         req.Priority,
		Status:           req.Status,
	}, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusCreated, res)
}

func (h *SplitsHandler) UpdateRule(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	ruleID, err := uuid.Parse(chi.URLParam(r, "ruleId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid ruleId."))
		return
	}
	req, err := httpserver.DecodeJSON[struct {
		Name             string                  `json:"name"`
		AllocationType   domain.AllocationType   `json:"allocationType"`
		FixedAmountMinor *money.MinorUnits       `json:"fixedAmountMinor"`
		PercentageBPS    *money.BasisPoints      `json:"percentageBps"`
		Priority         int16                   `json:"priority"`
		Status           *domain.SplitRuleStatus `json:"status"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	res, err := h.ruleSvc.UpdateRule(r.Context(), p.UserID, ruleID, service.UpdateSplitRuleInput{
		Name:             req.Name,
		AllocationType:   req.AllocationType,
		FixedAmountMinor: req.FixedAmountMinor,
		PercentageBPS:    req.PercentageBPS,
		Priority:         req.Priority,
		Status:           req.Status,
	}, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *SplitsHandler) UpdateRuleStatus(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	ruleID, err := uuid.Parse(chi.URLParam(r, "ruleId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid ruleId."))
		return
	}
	req, err := httpserver.DecodeJSON[struct {
		Status domain.SplitRuleStatus `json:"status"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	res, err := h.ruleSvc.UpdateRuleStatus(r.Context(), p.UserID, ruleID, req.Status, clientIP(r), clientUserAgent(r))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *SplitsHandler) DeleteRule(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	ruleID, err := uuid.Parse(chi.URLParam(r, "ruleId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid ruleId."))
		return
	}
	if err := h.ruleSvc.DeleteRule(r.Context(), p.UserID, ruleID, clientIP(r), clientUserAgent(r)); err != nil {
		problem.Write(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *SplitsHandler) RunNowPreview(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	res, err := h.engine.RunNowPreview(r.Context(), p.UserID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *SplitsHandler) RunNowExecute(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	if !checkRateLimit(w, r, h.runNowLim, "split-run-now:"+p.UserID.String()) {
		return
	}
	idemKey := r.Header.Get("Idempotency-Key")
	var salaryDepositID *uuid.UUID
	if r.ContentLength > 0 {
		req, err := httpserver.DecodeJSON[struct {
			SalaryDepositID *uuid.UUID `json:"salaryDepositId"`
		}](w, r)
		if err != nil {
			problem.Write(w, r, err)
			return
		}
		salaryDepositID = req.SalaryDepositID
	}
	res, err := h.engine.ExecuteManualRunNow(r.Context(), p.UserID, idemKey, salaryDepositID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *SplitsHandler) ListHistory(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	res, err := h.engine.ListHistory(r.Context(), p.UserID, r.URL.Query().Get("status"), parseIntQuery(r, "page", 0), parseIntQuery(r, "size", 10))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *SplitsHandler) GetHistoryDetail(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	execID, err := uuid.Parse(chi.URLParam(r, "executionId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid executionId."))
		return
	}
	res, err := h.engine.GetExecutionDetail(r.Context(), p.UserID, execID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}
