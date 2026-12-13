package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/httpserver"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/service"
)

type DashboardTxHandler struct {
	dashSvc *service.DashboardService
	txSvc   *service.TransactionService
}

func NewDashboardTxHandler(dashSvc *service.DashboardService, txSvc *service.TransactionService) *DashboardTxHandler {
	return &DashboardTxHandler{dashSvc: dashSvc, txSvc: txSvc}
}

func (h *DashboardTxHandler) GetSummary(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	res, err := h.dashSvc.GetSummary(r.Context(), p.UserID, parseIntQuery(r, "months", 6))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *DashboardTxHandler) ListTransactions(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	q := r.URL.Query()
	res, err := h.txSvc.List(
		r.Context(),
		p.UserID,
		q.Get("scope"),
		q.Get("status"),
		q.Get("search"),
		q.Get("from"),
		q.Get("to"),
		parseIntQuery(r, "page", 0),
		parseIntQuery(r, "size", 10),
	)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *DashboardTxHandler) GetTransactionReceipt(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	txID, err := uuid.Parse(chi.URLParam(r, "transactionId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid transactionId."))
		return
	}
	res, err := h.txSvc.GetReceipt(r.Context(), p.UserID, txID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *DashboardTxHandler) DownloadReceiptPDF(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	txID, err := uuid.Parse(chi.URLParam(r, "transactionId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid transactionId."))
		return
	}
	filename, raw, err := h.txSvc.GenerateReceiptPDF(r.Context(), p.UserID, txID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (h *DashboardTxHandler) DownloadStatementCSV(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	q := r.URL.Query()
	raw, err := h.txSvc.GenerateStatementCSV(r.Context(), p.UserID, q.Get("scope"), q.Get("from"), q.Get("to"))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=UTF-8")
	w.Header().Set("Content-Disposition", `attachment; filename="paysplit-statement.csv"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (h *DashboardTxHandler) DownloadStatementPDF(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	q := r.URL.Query()
	raw, err := h.txSvc.GenerateStatementPDF(r.Context(), p.UserID, q.Get("scope"), q.Get("from"), q.Get("to"))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="paysplit-statement.pdf"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}
