package app_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/app"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/config"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/db"
	"github.com/shakourllahfashola-dev/paysplit-backend/migrations"
)

type spyEmailSender struct {
	mu       sync.Mutex
	messages []domain.EmailMessage
}

func (s *spyEmailSender) IsConfigured() bool   { return true }
func (s *spyEmailSender) ProviderName() string { return "TEST_SPY" }
func (s *spyEmailSender) Send(_ context.Context, msg domain.EmailMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = append(s.messages, msg)
	return nil
}

func (s *spyEmailSender) lastOTPFor(email string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	re := regexp.MustCompile(`\b(\d{6})\b`)
	for i := len(s.messages) - 1; i >= 0; i-- {
		if strings.EqualFold(s.messages[i].To, email) {
			if m := re.FindStringSubmatch(s.messages[i].TextBody); m != nil {
				return m[1]
			}
		}
	}
	return ""
}

type stubPaymentGateway struct {
	mu           sync.Mutex
	transferMode domain.TransferStatus
}

func (g *stubPaymentGateway) IsConfigured() bool { return true }
func (g *stubPaymentGateway) ProvisionVirtualAccount(_ context.Context, userID uuid.UUID, _, first, last, _ string) (domain.VirtualAccountResult, error) {
	acct := fmt.Sprintf("90%08d", time.Now().UnixNano()%100_000_000)
	return domain.VirtualAccountResult{
		ProviderName:         "PAYSTACK",
		ProviderCustomerCode: "CUS_" + userID.String()[:8],
		ProviderAccountID:    "DVA_" + userID.String()[:8],
		BankName:             "Wema Bank",
		AccountNumber:        acct,
		AccountName:          "PAYSPLIT / " + strings.ToUpper(first+" "+last),
		CurrencyCode:         "NGN",
	}, nil
}

func (g *stubPaymentGateway) ListBanks(_ context.Context, _ string) ([]domain.BankInfo, error) {
	return []domain.BankInfo{
		{Code: "058", Name: "Guaranty Trust Bank", Slug: "gtbank"},
		{Code: "044", Name: "Access Bank", Slug: "access-bank"},
	}, nil
}

func (g *stubPaymentGateway) ResolveBankAccount(_ context.Context, bankCode, accountNumber string) (domain.ResolvedBankAccount, error) {
	return domain.ResolvedBankAccount{
		BankCode:      bankCode,
		BankName:      "Guaranty Trust Bank",
		AccountNumber: accountNumber,
		AccountName:   "MAMA OKAFOR",
	}, nil
}

func (g *stubPaymentGateway) InitiateTransfer(_ context.Context, req domain.TransferRequest) (domain.TransferResult, error) {
	g.mu.Lock()
	mode := g.transferMode
	g.mu.Unlock()
	if mode == "" {
		mode = domain.TransferPending
	}
	return domain.TransferResult{
		Status:            mode,
		ProviderReference: req.IdempotencyReference,
		RecipientCode:     "RCP_" + req.BankCode,
		GatewayMessage:    "Transfer accepted",
	}, nil
}

func (g *stubPaymentGateway) GetTransferStatus(_ context.Context, ref string) (domain.TransferResult, error) {
	return domain.TransferResult{Status: domain.TransferSuccess, ProviderReference: ref}, nil
}

func setupIntegrationApp(t *testing.T) (*app.Application, *pgxpool.Pool, *spyEmailSender, *stubPaymentGateway) {
	t.Helper()
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping PostgreSQL integration suite")
	}

	ctx := context.Background()
	cfg := config.Config{
		AppEnv:            "test",
		Port:              8080,
		DatabaseURL:       dbURL,
		DBMaxConns:        6,
		DBMinConns:        1,
		AutoMigrate:       true,
		CORSAllowedOrigins: []string{"http://localhost:3000"},
		JWTSecret:         "test-jwt-secret-key-at-least-32-bytes-long-2026",
		AccessTokenTTL:    15 * time.Minute,
		RefreshTokenTTL:   7 * 24 * time.Hour,
		RememberMeTTL:     30 * 24 * time.Hour,
		SeedAdminEnabled:  true,
		SeedAdminEmail:    "admin@paysplit.ng",
		SeedAdminPassword: "AdminPaySplit123!",
		Paystack:          config.PaystackConfig{WebhookSecret: "paystack-test-webhook-secret"},
		Dojah:             config.DojahConfig{WebhookSecret: "dojah-test-webhook-secret"},
	}

	pool, err := db.NewPool(ctx, cfg)
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	t.Cleanup(pool.Close)

	migrator := db.NewMigrator(pool, migrations.FS)
	if _, err := migrator.Up(ctx); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	// Verify second run is idempotent.
	if applied, err := migrator.Up(ctx); err != nil || applied != 0 {
		t.Fatalf("expected 0 migrations on second Up, got %d err=%v", applied, err)
	}

	// Clean slate for test isolation.
	_, err = pool.Exec(ctx, `
		TRUNCATE TABLE
			admin_test_payins, notifications, notification_preferences,
			webhook_events, external_transfers, split_execution_items, split_executions,
			salary_deposits, split_rules, beneficiaries, wallets,
			ledger_entries, ledger_transactions, ledger_accounts,
			salary_accounts, kyc_verifications, refresh_tokens,
			password_reset_tokens, email_verification_tokens, audit_logs, users
		CASCADE
	`)
	if err != nil {
		t.Fatalf("truncate test tables: %v", err)
	}

	emailSpy := &spyEmailSender{}
	payStub := &stubPaymentGateway{transferMode: domain.TransferPending}

	application, err := app.Build(
		cfg,
		pool,
		nil,
		"test",
		app.WithEmailSender(emailSpy),
		app.WithPaymentGateway(payStub),
	)
	if err != nil {
		t.Fatalf("build app: %v", err)
	}
	if err := application.AuthService.SeedLocalAdmin(ctx); err != nil {
		t.Fatalf("seed admin: %v", err)
	}

	return application, pool, emailSpy, payStub
}

func doReq(t *testing.T, router http.Handler, method, path, token string, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if raw, ok := body.([]byte); ok {
			buf.Write(raw)
		} else {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatalf("encode body: %v", err)
			}
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func decodeMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode JSON (status=%d body=%s): %v", rec.Code, rec.Body.String(), err)
	}
	return m
}

func TestEndToEndCustomerAndAdminPostgreSQLFlows(t *testing.T) {
	application, _, emailSpy, _ := setupIntegrationApp(t)
	r := application.Router

	custEmail := "ada@example.com"

	// 1. Register Customer & Verify Email OTP
	regRec := doReq(t, r, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"firstName":       "Ada",
		"lastName":        "Okafor",
		"email":           custEmail,
		"password":        "StrongPass123",
		"confirmPassword": "StrongPass123",
	}, nil)
	if regRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 register, got %d: %s", regRec.Code, regRec.Body.String())
	}

	otp := emailSpy.lastOTPFor(custEmail)
	if len(otp) != 6 {
		t.Fatalf("expected 6-digit OTP email, got %q", otp)
	}

	verRec := doReq(t, r, http.MethodPost, "/api/v1/auth/verify-email", "", map[string]any{
		"email": custEmail,
		"code":  otp,
	}, nil)
	if verRec.Code != http.StatusOK {
		t.Fatalf("expected 200 verify-email, got %d: %s", verRec.Code, verRec.Body.String())
	}
	verBody := decodeMap(t, verRec)
	custToken := verBody["accessToken"].(string)
	custRefresh := verBody["refreshToken"].(string)
	userID := verBody["user"].(map[string]any)["id"].(string)

	// 2. Refresh rotation & reuse detection
	refRec := doReq(t, r, http.MethodPost, "/api/v1/auth/refresh", "", map[string]any{
		"refreshToken": custRefresh,
	}, nil)
	if refRec.Code != http.StatusOK {
		t.Fatalf("expected 200 refresh, got %d: %s", refRec.Code, refRec.Body.String())
	}
	custToken = decodeMap(t, refRec)["accessToken"].(string)

	reuseRec := doReq(t, r, http.MethodPost, "/api/v1/auth/refresh", "", map[string]any{
		"refreshToken": custRefresh,
	}, nil)
	if reuseRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on refresh token reuse, got %d", reuseRec.Code)
	}

	// Re-login after family revocation
	loginRec := doReq(t, r, http.MethodPost, "/api/v1/auth/login", "", map[string]any{
		"email":      custEmail,
		"password":   "StrongPass123",
		"rememberMe": true,
	}, nil)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("expected 200 login, got %d: %s", loginRec.Code, loginRec.Body.String())
	}
	custToken = decodeMap(t, loginRec)["accessToken"].(string)

	// 3. Portal Isolation Check: Customer cannot hit Admin endpoints
	adminForbidden := doReq(t, r, http.MethodGet, "/api/v1/admin/overview", custToken, nil, nil)
	if adminForbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for customer on admin route, got %d", adminForbidden.Code)
	}

	// 4. Pre-KYC Draft Rule Allowed, Activation & Financial Actions Blocked (FR-06)
	walRec := doReq(t, r, http.MethodPost, "/api/v1/wallets", custToken, map[string]any{
		"name":              "Emergency Savings",
		"category":          "EMERGENCY",
		"description":       "Rainy day fund",
		"targetAmountMinor": 50_000_000,
	}, nil)
	if walRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 pre-KYC wallet create, got %d: %s", walRec.Code, walRec.Body.String())
	}
	walletID := decodeMap(t, walRec)["id"].(string)

	benRec := doReq(t, r, http.MethodPost, "/api/v1/beneficiaries", custToken, map[string]any{
		"name":          "Mum",
		"bankCode":      "058",
		"accountNumber": "0123456789",
		"category":      "Family",
		"narration":     "Monthly support",
	}, nil)
	if benRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 pre-KYC beneficiary create, got %d: %s", benRec.Code, benRec.Body.String())
	}
	benID := decodeMap(t, benRec)["id"].(string)

	// Beneficiary list must mask accountNumber
	benListRec := doReq(t, r, http.MethodGet, "/api/v1/beneficiaries", custToken, nil, nil)
	benListRaw := benListRec.Body.String()
	if strings.Contains(benListRaw, "0123456789") || !strings.Contains(benListRaw, "****6789") {
		t.Fatalf("expected masked account number in beneficiary list, got: %s", benListRaw)
	}

	// Draft rule succeeds pre-KYC; Active rule is blocked
	draftRuleRec := doReq(t, r, http.MethodPost, "/api/v1/split-rules", custToken, map[string]any{
		"name":             "Emergency 20%",
		"destinationType":  "WALLET",
		"destinationId":    walletID,
		"allocationType":   "PERCENTAGE",
		"percentageBps":    2000,
		"priority":         1,
		"status":           "DRAFT",
	}, nil)
	if draftRuleRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 draft split rule pre-KYC, got %d: %s", draftRuleRec.Code, draftRuleRec.Body.String())
	}
	walletRuleID := decodeMap(t, draftRuleRec)["id"].(string)

	blockedActivate := doReq(t, r, http.MethodPatch, "/api/v1/split-rules/"+walletRuleID+"/status", custToken, map[string]any{
		"status": "ACTIVE",
	}, nil)
	if blockedActivate.Code != http.StatusForbidden {
		t.Fatalf("expected 403 activating rule pre-KYC, got %d", blockedActivate.Code)
	}

	// 5. Complete Onboarding Profile -> KYC BVN -> Liveness (auto-provisions DVA)
	profRec := doReq(t, r, http.MethodPut, "/api/v1/onboarding/profile", custToken, map[string]any{
		"countryCode": "NG",
		"phoneNumber": "+2348012345678",
	}, nil)
	if profRec.Code != http.StatusOK {
		t.Fatalf("expected 200 onboarding profile, got %d: %s", profRec.Code, profRec.Body.String())
	}

	kycRec := doReq(t, r, http.MethodPost, "/api/v1/kyc/verify-identity", custToken, map[string]any{
		"regionCode": "NG",
		"idType":     "BVN",
		"idValue":    "22222222222",
	}, nil)
	if kycRec.Code != http.StatusOK {
		t.Fatalf("expected 200 kyc verify-identity, got %d: %s", kycRec.Code, kycRec.Body.String())
	}

	liveRec := doReq(t, r, http.MethodPost, "/api/v1/kyc/liveness", custToken, map[string]any{
		"selfieBase64": "data:image/png;base64,iVBORw0KGgo=",
	}, nil)
	if liveRec.Code != http.StatusOK {
		t.Fatalf("expected 200 liveness, got %d: %s", liveRec.Code, liveRec.Body.String())
	}
	liveBody := decodeMap(t, liveRec)
	dvaAccountNumber := liveBody["salaryAccount"].(map[string]any)["accountNumber"].(string)

	// Set Salary Schedule
	schedRec := doReq(t, r, http.MethodPut, "/api/v1/salary-account/schedule", custToken, map[string]any{
		"employerName":        "Paystack Labs",
		"expectedSalaryMinor": 60_000_000,
		"expectedSalaryDay":   28,
	}, nil)
	if schedRec.Code != http.StatusOK {
		t.Fatalf("expected 200 salary schedule, got %d: %s", schedRec.Code, schedRec.Body.String())
	}

	// Activate wallet rule + add active beneficiary fixed rule
	actRec := doReq(t, r, http.MethodPatch, "/api/v1/split-rules/"+walletRuleID+"/status", custToken, map[string]any{
		"status": "ACTIVE",
	}, nil)
	if actRec.Code != http.StatusOK {
		t.Fatalf("expected 200 activate wallet rule, got %d: %s", actRec.Code, actRec.Body.String())
	}

	benRuleRec := doReq(t, r, http.MethodPost, "/api/v1/split-rules", custToken, map[string]any{
		"name":             "Mum Allowance",
		"destinationType":  "BENEFICIARY",
		"destinationId":    benID,
		"allocationType":   "FIXED",
		"fixedAmountMinor": 10_000_000, // ₦100,000
		"priority":         2,
		"status":           "ACTIVE",
	}, nil)
	if benRuleRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 active beneficiary rule, got %d: %s", benRuleRec.Code, benRuleRec.Body.String())
	}

	// Duplicate destination rule must return 409
	dupRuleRec := doReq(t, r, http.MethodPost, "/api/v1/split-rules", custToken, map[string]any{
		"name":             "Duplicate Wallet Rule",
		"destinationType":  "WALLET",
		"destinationId":    walletID,
		"allocationType":   "FIXED",
		"fixedAmountMinor": 500_000,
		"priority":         3,
	}, nil)
	if dupRuleRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 duplicate destination rule, got %d", dupRuleRec.Code)
	}

	// 6. Paystack Signed Webhook charge.success (₦600,000 = 60,000,000 kobo)
	webhookPayload, _ := json.Marshal(map[string]any{
		"event": "charge.success",
		"data": map[string]any{
			"id":        9001,
			"reference": "PSK_SAL_001",
			"amount":    60_000_000,
			"metadata": map[string]any{
				"receiver_account_number": dvaAccountNumber,
			},
			"authorization": map[string]any{
				"sender_name": "Paystack Labs Payroll",
			},
		},
	})
	mac := hmac.New(sha512.New, []byte("paystack-test-webhook-secret"))
	_, _ = mac.Write(webhookPayload)
	sig := hex.EncodeToString(mac.Sum(nil))

	whRec := doReq(t, r, http.MethodPost, "/api/v1/webhooks/paystack", "", webhookPayload, map[string]string{
		"x-paystack-signature": sig,
	})
	if whRec.Code != http.StatusOK || decodeMap(t, whRec)["status"] != "processed" {
		t.Fatalf("expected processed paystack webhook, got %d: %s", whRec.Code, whRec.Body.String())
	}

	// Duplicate webhook must be ignored idempotently
	whDup := doReq(t, r, http.MethodPost, "/api/v1/webhooks/paystack", "", webhookPayload, map[string]string{
		"x-paystack-signature": sig,
	})
	if whDup.Code != http.StatusOK || decodeMap(t, whDup)["status"] != "duplicate_ignored" {
		t.Fatalf("expected duplicate_ignored webhook, got %d: %s", whDup.Code, whDup.Body.String())
	}

	// Verify wallet got 20% of ₦600,000 = ₦120,000 (12,000,000), pending payout = ₦100,000, salary balance = ₦380,000
	dashRec := doReq(t, r, http.MethodGet, "/api/v1/dashboard/summary?months=6", custToken, nil, nil)
	if dashRec.Code != http.StatusOK {
		t.Fatalf("expected 200 dashboard summary, got %d", dashRec.Code)
	}
	dash := decodeMap(t, dashRec)
	if int64(dash["totalWalletBalanceMinor"].(float64)) != 12_000_000 {
		t.Fatalf("expected 12000000 in wallet, got %v", dash["totalWalletBalanceMinor"])
	}
	if int64(dash["pendingPayoutMinor"].(float64)) != 10_000_000 {
		t.Fatalf("expected 10000000 pending payout, got %v", dash["pendingPayoutMinor"])
	}
	if int64(dash["salaryBalanceMinor"].(float64)) != 38_000_000 {
		t.Fatalf("expected 38000000 remaining salary, got %v", dash["salaryBalanceMinor"])
	}

	// 7. Transfer failure webhook reverses pending payout back to USER_SALARY & restores unallocated amount
	histRec := doReq(t, r, http.MethodGet, "/api/v1/splits/history", custToken, nil, nil)
	histBody := decodeMap(t, histRec)
	execID := histBody["items"].([]any)[0].(map[string]any)["id"].(string)

	execDetail := decodeMap(t, doReq(t, r, http.MethodGet, "/api/v1/splits/history/"+execID, custToken, nil, nil))
	var transferRef string
	for _, rawItem := range execDetail["items"].([]any) {
		it := rawItem.(map[string]any)
		if it["destinationType"] == "BENEFICIARY" {
			transferRef = it["transferProviderReference"].(string)
		}
	}
	if transferRef == "" {
		t.Fatal("expected beneficiary transferProviderReference")
	}

	failPayload, _ := json.Marshal(map[string]any{
		"event": "transfer.failed",
		"data": map[string]any{
			"id":        9002,
			"reference": transferRef,
			"reason":    "Destination bank timeout",
		},
	})
	mac2 := hmac.New(sha512.New, []byte("paystack-test-webhook-secret"))
	_, _ = mac2.Write(failPayload)
	sig2 := hex.EncodeToString(mac2.Sum(nil))
	failWh := doReq(t, r, http.MethodPost, "/api/v1/webhooks/paystack", "", failPayload, map[string]string{
		"x-paystack-signature": sig2,
	})
	if failWh.Code != http.StatusOK {
		t.Fatalf("expected 200 transfer.failed webhook, got %d: %s", failWh.Code, failWh.Body.String())
	}

	dashAfterFail := decodeMap(t, doReq(t, r, http.MethodGet, "/api/v1/dashboard/summary", custToken, nil, nil))
	if int64(dashAfterFail["pendingPayoutMinor"].(float64)) != 0 || int64(dashAfterFail["salaryBalanceMinor"].(float64)) != 48_000_000 {
		t.Fatalf("expected pending=0 salary=48000000 after reversal, got pending=%v salary=%v",
			dashAfterFail["pendingPayoutMinor"], dashAfterFail["salaryBalanceMinor"])
	}

	// 8. Move Wallet Funds Back to Salary -> excluded from splittableAvailableMinor!
	moveRec := doReq(t, r, http.MethodPost, "/api/v1/wallets/"+walletID+"/move-to-salary", custToken, map[string]any{
		"amountMinor":    2_000_000,
		"idempotencyKey": "move-1",
	}, nil)
	if moveRec.Code != http.StatusOK {
		t.Fatalf("expected 200 move-to-salary, got %d: %s", moveRec.Code, moveRec.Body.String())
	}

	preview := decodeMap(t, doReq(t, r, http.MethodGet, "/api/v1/splits/run-now/preview", custToken, nil, nil))
	if int64(preview["totalSalaryBalanceMinor"].(float64)) != 50_000_000 ||
		int64(preview["splittableAvailableMinor"].(float64)) != 48_000_000 ||
		int64(preview["returnedWalletFundsExcludedMinor"].(float64)) != 2_000_000 {
		t.Fatalf("returned wallet funds exclusion mismatch: %+v", preview)
	}

	// 9. Transactions list + CSV & PDF exports
	txList := decodeMap(t, doReq(t, r, http.MethodGet, "/api/v1/transactions", custToken, nil, nil))
	txID := txList["items"].([]any)[0].(map[string]any)["id"].(string)

	pdfRec := doReq(t, r, http.MethodGet, "/api/v1/transactions/"+txID+"/receipt.pdf", custToken, nil, nil)
	if pdfRec.Code != http.StatusOK || !bytes.HasPrefix(pdfRec.Body.Bytes(), []byte("%PDF-")) {
		t.Fatalf("expected valid receipt PDF, got status %d", pdfRec.Code)
	}
	csvRec := doReq(t, r, http.MethodGet, "/api/v1/transactions/statement.csv", custToken, nil, nil)
	if csvRec.Code != http.StatusOK || !strings.Contains(csvRec.Body.String(), "Total Inflow") {
		t.Fatalf("expected valid CSV statement, got status %d", csvRec.Code)
	}

	// 10. Admin Portal Flow (Admin Login -> Overview -> Test Pay-In -> Audit Logs -> Suspend Customer)
	adminLogin := doReq(t, r, http.MethodPost, "/api/v1/admin/auth/login", "", map[string]any{
		"email":    "admin@paysplit.ng",
		"password": "AdminPaySplit123!",
	}, nil)
	if adminLogin.Code != http.StatusOK {
		t.Fatalf("expected 200 admin login, got %d: %s", adminLogin.Code, adminLogin.Body.String())
	}
	adminToken := decodeMap(t, adminLogin)["accessToken"].(string)

	adminOverview := decodeMap(t, doReq(t, r, http.MethodGet, "/api/v1/admin/overview", adminToken, nil, nil))
	if int64(adminOverview["totalUsers"].(float64)) != 1 {
		t.Fatalf("expected 1 registered user in admin overview, got %v", adminOverview["totalUsers"])
	}

	payInRec := doReq(t, r, http.MethodPost, "/api/v1/admin/pay-ins", adminToken, map[string]any{
		"userId":           userID,
		"amountMinor":      25_000_000,
		"senderName":       "Admin Bonus Pay-In",
		"triggerAutoSplit": false,
	}, map[string]string{"Idempotency-Key": "admin-test-1"})
	if payInRec.Code != http.StatusOK {
		t.Fatalf("expected 200 admin pay-in, got %d: %s", payInRec.Code, payInRec.Body.String())
	}

	auditRec := decodeMap(t, doReq(t, r, http.MethodGet, "/api/v1/admin/audit-logs", adminToken, nil, nil))
	if int64(auditRec["totalItems"].(float64)) == 0 {
		t.Fatal("expected audit logs to be recorded")
	}

	suspRec := doReq(t, r, http.MethodPatch, "/api/v1/admin/users/"+userID+"/status", adminToken, map[string]any{
		"active": false,
		"reason": "Compliance check",
	}, nil)
	if suspRec.Code != http.StatusOK {
		t.Fatalf("expected 200 suspend customer, got %d: %s", suspRec.Code, suspRec.Body.String())
	}

	// Suspended customer token must be rejected
	custDenied := doReq(t, r, http.MethodGet, "/api/v1/auth/me", custToken, nil, nil)
	if custDenied.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for suspended customer, got %d", custDenied.Code)
	}
}
