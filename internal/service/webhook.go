package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/config"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/db"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/security"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/repository/postgres"
)

type WebhookService struct {
	cfg        config.Config
	txMgr      *db.TxManager
	splitRepo  *postgres.SplitRepository
	salaryRepo *postgres.SalaryAccountRepository
	kycRepo    *postgres.KYCRepository
	userRepo   *postgres.UserRepository
	splitEng   *SplitEngine
	onboarding *OnboardingService
	notif      *NotificationService
}

func NewWebhookService(
	cfg config.Config,
	txMgr *db.TxManager,
	splitRepo *postgres.SplitRepository,
	salaryRepo *postgres.SalaryAccountRepository,
	kycRepo *postgres.KYCRepository,
	userRepo *postgres.UserRepository,
	splitEng *SplitEngine,
	onboarding *OnboardingService,
	notif *NotificationService,
) *WebhookService {
	return &WebhookService{
		cfg:        cfg,
		txMgr:      txMgr,
		splitRepo:  splitRepo,
		salaryRepo: salaryRepo,
		kycRepo:    kycRepo,
		userRepo:   userRepo,
		splitEng:   splitEng,
		onboarding: onboarding,
		notif:      notif,
	}
}

type WebhookAckResponse struct {
	Status    string `json:"status"`
	EventType string `json:"eventType,omitempty"`
	EventID   string `json:"eventId,omitempty"`
}

func (s *WebhookService) HandlePaystackWebhook(ctx context.Context, rawBody []byte, signature string) (WebhookAckResponse, error) {
	if len(rawBody) == 0 {
		return WebhookAckResponse{}, problem.BadRequest("EMPTY_WEBHOOK_PAYLOAD", "Webhook payload cannot be empty.")
	}
	secret := s.cfg.Paystack.WebhookSecret
	if secret == "" || strings.Contains(secret, "placeholder") {
		if s.cfg.Paystack.SecretKey != "" && !strings.Contains(s.cfg.Paystack.SecretKey, "placeholder") {
			secret = s.cfg.Paystack.SecretKey
		} else {
			secret = "local-paystack-webhook-secret"
		}
	}
	if !security.VerifyHMACSHA512(rawBody, signature, secret) {
		return WebhookAckResponse{}, problem.Unauthorized("INVALID_WEBHOOK_SIGNATURE", "Invalid Paystack webhook signature.")
	}

	var payload struct {
		Event string         `json:"event"`
		Data  map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rawBody, &payload); err != nil || payload.Event == "" {
		return WebhookAckResponse{}, problem.BadRequest("INVALID_WEBHOOK_JSON", "Malformed Paystack webhook payload.")
	}

	eventID := extractPaystackEventID(payload.Event, payload.Data, rawBody)
	ev, err := s.splitRepo.InsertWebhookEvent(ctx, nil, domain.WebhookEvent{
		Provider:        "PAYSTACK",
		ProviderEventID: eventID,
		EventType:       payload.Event,
		PayloadHash:     security.SHA256Hex(string(rawBody)),
		RawPayload:      rawBody,
		Status:          domain.WebhookReceived,
	})
	if err != nil {
		if errors.Is(err, postgres.ErrDuplicateWebhook) {
			return WebhookAckResponse{Status: "duplicate_ignored", EventType: payload.Event, EventID: eventID}, nil
		}
		return WebhookAckResponse{}, problem.Internal(err)
	}

	var processErr error
	var ignored bool
	switch payload.Event {
	case "charge.success":
		ignored, processErr = s.handlePaystackChargeSuccess(ctx, payload.Data)
	case "transfer.success":
		ref := stringField(payload.Data, "reference")
		if ref == "" {
			ignored = true
		} else {
			processErr = s.splitEng.SettleTransferByReference(ctx, ref, domain.TransferSuccess, ref, "Paystack webhook settled")
		}
	case "transfer.failed", "transfer.reversed":
		ref := stringField(payload.Data, "reference")
		if ref == "" {
			ignored = true
		} else {
			finalStatus := domain.TransferFailed
			if payload.Event == "transfer.reversed" {
				finalStatus = domain.TransferReversed
			}
			msg := stringField(payload.Data, "reason")
			if msg == "" {
				msg = payload.Event
			}
			processErr = s.splitEng.SettleTransferByReference(ctx, ref, finalStatus, ref, msg)
		}
	default:
		ignored = true
	}

	if processErr != nil {
		msg := processErr.Error()
		_ = s.splitRepo.UpdateWebhookEventStatus(ctx, nil, ev.ID, domain.WebhookFailed, &msg)
		return WebhookAckResponse{}, processErr
	}
	if ignored {
		_ = s.splitRepo.UpdateWebhookEventStatus(ctx, nil, ev.ID, domain.WebhookIgnored, nil)
		return WebhookAckResponse{Status: "ignored", EventType: payload.Event, EventID: eventID}, nil
	}

	_ = s.splitRepo.UpdateWebhookEventStatus(ctx, nil, ev.ID, domain.WebhookProcessed, nil)
	return WebhookAckResponse{Status: "processed", EventType: payload.Event, EventID: eventID}, nil
}

func (s *WebhookService) handlePaystackChargeSuccess(ctx context.Context, data map[string]any) (ignored bool, err error) {
	amountMinor := int64Field(data, "amount")
	if amountMinor <= 0 {
		return true, nil
	}
	providerRef := stringField(data, "reference")
	if providerRef == "" {
		providerRef = fmt.Sprintf("%v", data["id"])
	}

	salAcct, found := s.matchSalaryAccount(ctx, data)
	if !found || salAcct.Status != domain.SalaryAccountActive {
		return true, nil
	}

	senderName := extractPaystackSender(data)
	var dep domain.SalaryDeposit
	var isNew bool
	var phaseAExec domain.SplitExecution
	var phaseATransfers []domain.ExternalTransfer
	var phaseAExisted bool
	var phaseAErr error

	err = s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		d, created, rErr := s.splitEng.RecordIncomingSalaryInTx(ctx, tx, salAcct, providerRef, senderName, money.MinorUnits(amountMinor), time.Now().UTC())
		if rErr != nil {
			return rErr
		}
		dep = d
		isNew = created
		return nil
	})
	if err != nil {
		return false, err
	}

	if isNew {
		s.notif.NotifySalaryReceived(ctx, salAcct.UserID, dep.AmountMinor, dep.SenderName)
		// Run Phase A in its own ACID transaction, then Phase B outside DB tx.
		phaseAExec, phaseATransfers, phaseAExisted, phaseAErr = s.splitEng.ExecutePhaseAForDeposit(ctx, salAcct.UserID, dep.ID)
		if phaseAErr == nil && !phaseAExisted {
			s.splitEng.DispatchPhaseBOutsideTx(ctx, phaseAExec, phaseATransfers)
		}
	}
	return false, nil
}

func (s *WebhookService) matchSalaryAccount(ctx context.Context, data map[string]any) (domain.SalaryAccount, bool) {
	candidates := []string{
		nestedString(data, "metadata", "receiver_account_number"),
		nestedString(data, "authorization", "receiver_bank_account_number"),
		stringField(data, "account_number"),
	}
	for _, acctNum := range candidates {
		if acctNum != "" {
			if sal, err := s.salaryRepo.GetByAccountNumber(ctx, nil, acctNum); err == nil {
				return sal, true
			}
		}
	}
	if custCode := nestedString(data, "customer", "customer_code"); custCode != "" {
		if sal, err := s.salaryRepo.GetByCustomerCode(ctx, nil, custCode); err == nil {
			return sal, true
		}
	}
	return domain.SalaryAccount{}, false
}

func (s *WebhookService) HandleDojahWebhook(ctx context.Context, rawBody []byte, signature string) error {
	if len(rawBody) == 0 {
		return problem.BadRequest("EMPTY_WEBHOOK_PAYLOAD", "Webhook payload cannot be empty.")
	}
	secret := s.cfg.Dojah.WebhookSecret
	if secret == "" || strings.Contains(secret, "placeholder") {
		secret = "local-dojah-webhook-secret"
	}
	if !security.VerifyHMACSHA256(rawBody, signature, secret) {
		return problem.Unauthorized("INVALID_WEBHOOK_SIGNATURE", "Invalid Dojah webhook signature.")
	}

	var payload map[string]any
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		return problem.BadRequest("INVALID_WEBHOOK_JSON", "Malformed Dojah webhook payload.")
	}

	eventID := stringField(payload, "reference_id")
	if eventID == "" {
		eventID = security.SHA256Hex(string(rawBody))
	}
	ev, err := s.splitRepo.InsertWebhookEvent(ctx, nil, domain.WebhookEvent{
		Provider:        "DOJAH",
		ProviderEventID: eventID,
		EventType:       "verification.updated",
		PayloadHash:     security.SHA256Hex(string(rawBody)),
		RawPayload:      rawBody,
		Status:          domain.WebhookReceived,
	})
	if err != nil {
		if errors.Is(err, postgres.ErrDuplicateWebhook) {
			return nil
		}
		return problem.Internal(err)
	}

	if ref := stringField(payload, "reference_id"); ref != "" {
		if kycRec, kErr := s.kycRepo.GetByProviderReference(ctx, nil, ref); kErr == nil {
			statusStr := strings.ToUpper(stringField(payload, "status"))
			var nextStatus domain.KYCStatus
			switch statusStr {
			case "APPROVED", "SUCCESS", "VERIFIED":
				nextStatus = domain.KYCApproved
			case "REJECTED", "FAILED":
				nextStatus = domain.KYCRejected
			}
			if nextStatus != "" {
				var reason *string
				if r := stringField(payload, "reason"); r != "" {
					reason = &r
				}
				_ = s.txMgr.WithinTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
					if _, uErr := s.kycRepo.UpdateStatus(ctx, tx, kycRec.ID, nextStatus, reason); uErr != nil {
						return uErr
					}
					_, uErr := s.userRepo.UpdateKYCStatus(ctx, tx, kycRec.UserID, nextStatus)
					return uErr
				})
				if nextStatus == domain.KYCApproved {
					_, _ = s.onboarding.ProvisionSalaryAccount(ctx, kycRec.UserID)
				}
			}
		}
	}
	_ = s.splitRepo.UpdateWebhookEventStatus(ctx, nil, ev.ID, domain.WebhookProcessed, nil)
	return nil
}

func extractPaystackEventID(event string, data map[string]any, raw []byte) string {
	ref := stringField(data, "reference")
	if idVal, ok := data["id"]; ok && idVal != nil {
		return fmt.Sprintf("%s:%v:%s", event, idVal, ref)
	}
	if ref != "" {
		return event + ":" + ref
	}
	return event + ":" + security.SHA256Hex(string(raw))
}

func extractPaystackSender(data map[string]any) string {
	if s := nestedString(data, "authorization", "sender_name"); s != "" {
		return s
	}
	if s := nestedString(data, "customer", "first_name"); s != "" {
		last := nestedString(data, "customer", "last_name")
		return strings.TrimSpace(s + " " + last)
	}
	if s := stringField(data, "sender_name"); s != "" {
		return s
	}
	return "Paystack Salary Transfer"
}

func stringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func nestedString(m map[string]any, outer, inner string) string {
	if m == nil {
		return ""
	}
	sub, ok := m[outer].(map[string]any)
	if !ok {
		return ""
	}
	return stringField(sub, inner)
}

func int64Field(m map[string]any, key string) int64 {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case json.Number:
		n, _ := v.Int64()
		return n
	default:
		return 0
	}
}
