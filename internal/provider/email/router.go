package email

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/shakourllahfashola-dev/paysplit-backend/internal/config"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
)

// RoutingSender delivers emails via Brevo HTTPS API first, falling back to Resend or structured dev logs.
type RoutingSender struct {
	brevo      config.BrevoConfig
	resend     config.ResendConfig
	httpClient *http.Client
	logger     *slog.Logger
}

func NewRoutingSender(brevo config.BrevoConfig, resend config.ResendConfig, httpClient *http.Client, logger *slog.Logger) *RoutingSender {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &RoutingSender{
		brevo:      brevo,
		resend:     resend,
		httpClient: httpClient,
		logger:     logger,
	}
}

func (s *RoutingSender) brevoEnabled() bool {
	return s.brevo.APIKey != "" &&
		!strings.Contains(s.brevo.APIKey, "placeholder") &&
		s.brevo.SenderEmail != ""
}

func (s *RoutingSender) resendEnabled() bool {
	return s.resend.APIKey != "" &&
		!strings.Contains(s.resend.APIKey, "placeholder") &&
		s.resend.FromEmail != ""
}

func (s *RoutingSender) IsConfigured() bool {
	return s.brevoEnabled() || s.resendEnabled()
}

func (s *RoutingSender) ProviderName() string {
	switch {
	case s.brevoEnabled():
		return "BREVO"
	case s.resendEnabled():
		return "RESEND"
	default:
		return "LOG_FALLBACK"
	}
}

func (s *RoutingSender) Send(ctx context.Context, msg domain.EmailMessage) error {
	if s.brevoEnabled() {
		if err := s.sendBrevo(ctx, msg); err == nil {
			return nil
		} else if !s.resendEnabled() {
			return err
		} else {
			s.logger.Warn("brevo_send_failed_falling_back_to_resend", slog.Any("error", err))
		}
	}

	if s.resendEnabled() {
		return s.sendResend(ctx, msg)
	}

	s.logger.Info("email_dev_fallback",
		slog.String("to", msg.To),
		slog.String("category", msg.Category),
		slog.String("subject", msg.Subject),
	)
	return nil
}

func (s *RoutingSender) sendBrevo(ctx context.Context, msg domain.EmailMessage) error {
	baseURL := strings.TrimRight(s.brevo.BaseURL, "/")
	if baseURL == "" {
		baseURL = "https://api.brevo.com"
	}
	senderName := s.brevo.SenderName
	if senderName == "" {
		senderName = "PaySplit"
	}

	payload := map[string]any{
		"sender": map[string]string{
			"name":  senderName,
			"email": s.brevo.SenderEmail,
		},
		"to": []map[string]string{
			{"email": msg.To},
		},
		"subject":     msg.Subject,
		"htmlContent": msg.HTMLBody,
		"textContent": msg.TextBody,
	}
	raw, _ := json.Marshal(payload)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v3/smtp/email", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("api-key", s.brevo.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("brevo returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (s *RoutingSender) sendResend(ctx context.Context, msg domain.EmailMessage) error {
	payload := map[string]any{
		"from":    s.resend.FromEmail,
		"to":      []string{msg.To},
		"subject": msg.Subject,
		"html":    msg.HTMLBody,
		"text":    msg.TextBody,
	}
	raw, _ := json.Marshal(payload)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.resend.com/emails", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.resend.APIKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("resend returned HTTP %d", resp.StatusCode)
	}
	return nil
}
