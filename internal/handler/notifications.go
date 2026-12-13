package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/httpserver"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/service"
)

type NotificationsHandler struct {
	svc *service.NotificationService
}

func NewNotificationsHandler(svc *service.NotificationService) *NotificationsHandler {
	return &NotificationsHandler{svc: svc}
}

func (h *NotificationsHandler) List(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	res, err := h.svc.ListRecent(r.Context(), p.UserID, parseIntQuery(r, "limit", 20))
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *NotificationsHandler) MarkRead(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "notificationId"))
	if err != nil {
		problem.Write(w, r, problem.BadRequest("INVALID_ID", "Invalid notificationId."))
		return
	}
	res, err := h.svc.MarkRead(r.Context(), p.UserID, id)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, res)
}

func (h *NotificationsHandler) MarkAllRead(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	count, err := h.svc.MarkAllRead(r.Context(), p.UserID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]int64{"markedRead": count})
}

func (h *NotificationsHandler) GetPreferences(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	res, err := h.svc.GetPreferences(r.Context(), p.UserID)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, toPrefDTO(res))
}

func (h *NotificationsHandler) UpdatePreferences(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFromContext(r.Context())
	req, err := httpserver.DecodeJSON[struct {
		EmailSalaryReceived bool `json:"emailSalaryReceived"`
		EmailSplitCompleted bool `json:"emailSplitCompleted"`
		EmailTransferFailed bool `json:"emailTransferFailed"`
		EmailPaydayReminder bool `json:"emailPaydayReminder"`
		EmailMonthlySummary bool `json:"emailMonthlySummary"`
		InAppEnabled        bool `json:"inAppEnabled"`
	}](w, r)
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	res, err := h.svc.UpdatePreferences(r.Context(), domain.NotificationPreference{
		UserID:              p.UserID,
		EmailSalaryReceived: req.EmailSalaryReceived,
		EmailSplitCompleted: req.EmailSplitCompleted,
		EmailTransferFailed: req.EmailTransferFailed,
		EmailPaydayReminder: req.EmailPaydayReminder,
		EmailMonthlySummary: req.EmailMonthlySummary,
		InAppEnabled:        req.InAppEnabled,
	})
	if err != nil {
		problem.Write(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, toPrefDTO(res))
}

func toPrefDTO(p domain.NotificationPreference) map[string]any {
	return map[string]any{
		"emailSalaryReceived": p.EmailSalaryReceived,
		"emailSplitCompleted": p.EmailSplitCompleted,
		"emailTransferFailed": p.EmailTransferFailed,
		"emailPaydayReminder": p.EmailPaydayReminder,
		"emailMonthlySummary": p.EmailMonthlySummary,
		"inAppEnabled":        p.InAppEnabled,
		"updatedAt":           p.UpdatedAt,
	}
}
