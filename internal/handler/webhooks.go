package handler

import (
	"io"
	"net/http"

	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/httpserver"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/service"
)

type WebhooksHandler struct {
	svc *service.WebhookService
}

func NewWebhooksHandler(svc *service.WebhookService) *WebhooksHandler {
	return &WebhooksHandler{svc: svc}
}

func (h *WebhooksHandler) Paystack(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("MALFORMED_REQUEST", "Unable to read webhook body."))
		return
	}
	res, err := h.svc.HandlePaystackWebhook(r.Context(), raw, r.Header.Get("x-paystack-signature"))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *WebhooksHandler) Dojah(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("MALFORMED_REQUEST", "Unable to read webhook body."))
		return
	}
	if err := h.svc.HandleDojahWebhook(r.Context(), raw, r.Header.Get("x-dojah-signature")); err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]string{"message": "Dojah webhook processed"})
}
