package email

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/shakourllahfashola-dev/paysplit-backend/internal/config"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
)

func TestBrevoSendAndLogFallback(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v3/smtp/email" && r.Header.Get("api-key") == "xkeysib-real-key" {
			called = true
			w.WriteHeader(http.StatusCreated)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	sender := NewRoutingSender(
		config.BrevoConfig{BaseURL: srv.URL, APIKey: "xkeysib-real-key", SenderEmail: "no-reply@paysplit.ng", SenderName: "PaySplit"},
		config.ResendConfig{},
		srv.Client(),
		nil,
	)
	if !sender.IsConfigured() || sender.ProviderName() != "BREVO" {
		t.Fatalf("expected BREVO provider, got %s", sender.ProviderName())
	}
	if err := sender.Send(context.Background(), domain.EmailMessage{
		To: "user@example.com", Subject: "Verify", HTMLBody: "<p>123456</p>", TextBody: "123456", Category: "VERIFY",
	}); err != nil {
		t.Fatalf("unexpected send error: %v", err)
	}
	if !called {
		t.Fatal("expected Brevo HTTP endpoint to be called")
	}

	fallback := NewRoutingSender(config.BrevoConfig{}, config.ResendConfig{}, nil, nil)
	if fallback.IsConfigured() || fallback.ProviderName() != "LOG_FALLBACK" {
		t.Fatalf("expected LOG_FALLBACK, got %s", fallback.ProviderName())
	}
	if err := fallback.Send(context.Background(), domain.EmailMessage{To: "a@b.com", Subject: "Hi"}); err != nil {
		t.Fatalf("fallback should not error: %v", err)
	}
}
