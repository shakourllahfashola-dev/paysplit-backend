package paystack

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/config"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
)

func TestSandboxFallbacksWhenUnconfigured(t *testing.T) {
	c := NewClient(config.PaystackConfig{}, nil)
	if c.IsConfigured() {
		t.Fatal("expected unconfigured client")
	}

	ctx := context.Background()
	dva, err := c.ProvisionVirtualAccount(ctx, uuid.New(), "ada@example.com", "Ada", "Okafor", "+2348012345678")
	if err != nil {
		t.Fatalf("unexpected DVA error: %v", err)
	}
	if len(dva.AccountNumber) != 10 || dva.AccountNumber[:2] != "90" {
		t.Fatalf("expected 10-digit 90* Wema sandbox account, got %s", dva.AccountNumber)
	}

	if _, err := c.ResolveBankAccount(ctx, "058", "0000000000"); err == nil {
		t.Fatal("expected 0000000000 to fail resolution")
	}
	res, err := c.ResolveBankAccount(ctx, "058", "0123456789")
	if err != nil || res.AccountName == "" {
		t.Fatalf("expected valid sandbox resolution, got %+v err=%v", res, err)
	}
}

func TestHTTPResolveAndTransferAgainstMockServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/bank/resolve":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": true,
				"data":   map[string]any{"account_number": "0123456789", "account_name": "JANE DOE"},
			})
		case "/transferrecipient":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": true,
				"data":   map[string]any{"recipient_code": "RCP_123"},
			})
		case "/transfer":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":  true,
				"message": "Transfer queued",
				"data":    map[string]any{"reference": "split-1-item-1", "status": "pending"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient(config.PaystackConfig{BaseURL: srv.URL, SecretKey: "sk_live_mock"}, srv.Client())
	resolved, err := c.ResolveBankAccount(context.Background(), "058", "0123456789")
	if err != nil || resolved.AccountName != "JANE DOE" {
		t.Fatalf("unexpected resolve result: %+v err=%v", resolved, err)
	}

	txRes, err := c.InitiateTransfer(context.Background(), domain.TransferRequest{
		IdempotencyReference: "split-1-item-1",
		BankCode:             "058",
		AccountNumber:        "0123456789",
		AccountName:          "JANE DOE",
		AmountMinor:          500_000,
		CurrencyCode:         "NGN",
		Narration:            "Monthly support",
	})
	if err != nil {
		t.Fatalf("unexpected transfer error: %v", err)
	}
	if txRes.Status != domain.TransferPending || txRes.RecipientCode != "RCP_123" {
		t.Fatalf("unexpected transfer response: %+v", txRes)
	}
}
