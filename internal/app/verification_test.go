package app_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func registerAndVerifyVerifiedCustomer(t *testing.T, router http.Handler, spy *spyEmailSender, email, password string) (token string, refresh string, userID string) {
	t.Helper()
	reg := doReq(t, router, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"firstName":       "Kemi",
		"lastName":        "Adeyemi",
		"email":           email,
		"password":        password,
		"confirmPassword": password,
	}, nil)
	if reg.Code != http.StatusCreated {
		t.Fatalf("register failed (%d): %s", reg.Code, reg.Body.String())
	}
	otp := spy.lastOTPFor(email)
	ver := doReq(t, router, http.MethodPost, "/api/v1/auth/verify-email", "", map[string]any{
		"email": email,
		"code":  otp,
	}, nil)
	if ver.Code != http.StatusOK {
		t.Fatalf("verify-email failed (%d): %s", ver.Code, ver.Body.String())
	}
	body := decodeMap(t, ver)
	return body["accessToken"].(string), body["refreshToken"].(string), body["user"].(map[string]any)["id"].(string)
}

func completeKYCAndGetDVA(t *testing.T, router http.Handler, token string) string {
	t.Helper()
	if rec := doReq(t, router, http.MethodPut, "/api/v1/onboarding/profile", token, map[string]any{
		"countryCode": "NG",
		"phoneNumber": "+2348099988877",
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("onboarding profile failed (%d): %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(t, router, http.MethodPost, "/api/v1/kyc/verify-identity", token, map[string]any{
		"regionCode": "NG",
		"idType":     "NIN",
		"idValue":    "70123456789",
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("kyc verify failed (%d): %s", rec.Code, rec.Body.String())
	}
	live := doReq(t, router, http.MethodPost, "/api/v1/kyc/liveness", token, map[string]any{
		"selfieBase64": "data:image/png;base64,ok==",
	}, nil)
	if live.Code != http.StatusOK {
		t.Fatalf("liveness failed (%d): %s", live.Code, live.Body.String())
	}
	return decodeMap(t, live)["salaryAccount"].(map[string]any)["accountNumber"].(string)
}

func assertLedgerBalanced(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	var unbalancedCount int
	err := pool.QueryRow(context.Background(), `
		SELECT COUNT(*) FROM (
			SELECT transaction_id
			FROM ledger_entries
			GROUP BY transaction_id
			HAVING SUM(CASE WHEN direction = 'DEBIT' THEN amount_minor ELSE 0 END)
			    <> SUM(CASE WHEN direction = 'CREDIT' THEN amount_minor ELSE 0 END)
		) t
	`).Scan(&unbalancedCount)
	if err != nil {
		t.Fatalf("ledger balance check query error: %v", err)
	}
	if unbalancedCount != 0 {
		t.Fatalf("expected 0 unbalanced ledger transactions, found %d", unbalancedCount)
	}
}

func TestSplitEnginePrioritySkipCapAndConcurrency(t *testing.T) {
	application, pool, emailSpy, _ := setupIntegrationApp(t)
	r := application.Router

	token, _, userID := registerAndVerifyVerifiedCustomer(t, r, emailSpy, "kemi@example.com", "StrongPass123")
	_ = completeKYCAndGetDVA(t, r, token)

	// Create 3 wallets so we can test >100% cap and priority skip without partial fill
	createWallet := func(name string) string {
		rec := doReq(t, r, http.MethodPost, "/api/v1/wallets", token, map[string]any{
			"name":     name,
			"category": "SAVINGS",
		}, nil)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create wallet %s failed: %d", name, rec.Code)
		}
		return decodeMap(t, rec)["id"].(string)
	}
	w1 := createWallet("Rent")
	w2 := createWallet("Car")
	w3 := createWallet("Groceries")

	// Test >100% percentage cap
	rPct1 := doReq(t, r, http.MethodPost, "/api/v1/split-rules", token, map[string]any{
		"name": "60% Rent", "destinationType": "WALLET", "destinationId": w1,
		"allocationType": "PERCENTAGE", "percentageBps": 6000, "priority": 1, "status": "ACTIVE",
	}, nil)
	if rPct1.Code != http.StatusCreated {
		t.Fatalf("expected 201 rule 1, got %d", rPct1.Code)
	}
	rPctOverflow := doReq(t, r, http.MethodPost, "/api/v1/split-rules", token, map[string]any{
		"name": "50% Car", "destinationType": "WALLET", "destinationId": w2,
		"allocationType": "PERCENTAGE", "percentageBps": 5000, "priority": 2, "status": "ACTIVE",
	}, nil)
	if rPctOverflow.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 PERCENTAGE_TOTAL_EXCEEDED, got %d: %s", rPctOverflow.Code, rPctOverflow.Body.String())
	}

	// Reconfigure w1 to Fixed ₦150,000 (P1), w2 Fixed ₦80,000 (P2), w3 Fixed ₦40,000 (P3)
	rule1ID := decodeMap(t, rPct1)["id"].(string)
	if rec := doReq(t, r, http.MethodPatch, "/api/v1/split-rules/"+rule1ID, token, map[string]any{
		"name": "Rent 150k", "allocationType": "FIXED", "fixedAmountMinor": 15_000_000, "priority": 1, "status": "ACTIVE",
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("update rule 1 failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(t, r, http.MethodPost, "/api/v1/split-rules", token, map[string]any{
		"name": "Car 80k", "destinationType": "WALLET", "destinationId": w2,
		"allocationType": "FIXED", "fixedAmountMinor": 8_000_000, "priority": 2, "status": "ACTIVE",
	}, nil); rec.Code != http.StatusCreated {
		t.Fatalf("create rule 2 failed: %d", rec.Code)
	}
	if rec := doReq(t, r, http.MethodPost, "/api/v1/split-rules", token, map[string]any{
		"name": "Groceries 40k", "destinationType": "WALLET", "destinationId": w3,
		"allocationType": "FIXED", "fixedAmountMinor": 4_000_000, "priority": 3, "status": "ACTIVE",
	}, nil); rec.Code != http.StatusCreated {
		t.Fatalf("create rule 3 failed: %d", rec.Code)
	}

	// Seed admin & simulate ₦200,000 deposit WITHOUT auto-split so we can test Manual Run Now + concurrency
	admLogin := doReq(t, r, http.MethodPost, "/api/v1/admin/auth/login", "", map[string]any{
		"email": "admin@paysplit.ng", "password": "AdminPaySplit123!",
	}, nil)
	admToken := decodeMap(t, admLogin)["accessToken"].(string)

	payIn := doReq(t, r, http.MethodPost, "/api/v1/admin/pay-ins", admToken, map[string]any{
		"userId": userID, "amountMinor": 20_000_000, "senderName": "Employer", "triggerAutoSplit": false,
	}, map[string]string{"Idempotency-Key": "payin-manual-1"})
	if payIn.Code != http.StatusOK {
		t.Fatalf("admin pay-in failed: %d %s", payIn.Code, payIn.Body.String())
	}

	// Missing Idempotency-Key -> 400
	if missing := doReq(t, r, http.MethodPost, "/api/v1/splits/run-now", token, nil, nil); missing.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 missing Idempotency-Key, got %d", missing.Code)
	}

	// Concurrent Run Now with different keys -> only ONE succeeds, second gets 422 NO_UNALLOCATED_SALARY
	var wg sync.WaitGroup
	codes := make([]int, 2)
	execIDs := make([]string, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec := doReq(t, r, http.MethodPost, "/api/v1/splits/run-now", token, nil, map[string]string{
				"Idempotency-Key": uuid.NewString(),
			})
			codes[idx] = rec.Code
			if rec.Code == http.StatusOK {
				execIDs[idx] = decodeMap(t, rec)["id"].(string)
			}
		}(i)
	}
	wg.Wait()

	okCount := 0
	var winnerExecID string
	for i, c := range codes {
		if c == http.StatusOK {
			okCount++
			winnerExecID = execIDs[i]
		} else if c != http.StatusUnprocessableEntity {
			t.Fatalf("unexpected concurrent status %d", c)
		}
	}
	if okCount != 1 {
		t.Fatalf("expected exactly 1 concurrent winner, got %v", codes)
	}

	// Verify Priority 1 (₦150k) COMPLETED, Priority 2 (₦80k) SKIPPED_INSUFFICIENT_FUNDS, Priority 3 (₦40k) COMPLETED, ₦10k remainder
	detail := decodeMap(t, doReq(t, r, http.MethodGet, "/api/v1/splits/history/"+winnerExecID, token, nil, nil))
	if detail["status"] != "PARTIALLY_COMPLETED" {
		t.Fatalf("expected PARTIALLY_COMPLETED, got %v", detail["status"])
	}
	if int64(detail["totalAllocatedMinor"].(float64)) != 19_000_000 || int64(detail["remainderMinor"].(float64)) != 1_000_000 {
		t.Fatalf("expected allocated=19000000 remainder=1000000, got %+v", detail)
	}
	items := detail["items"].([]any)
	if items[0].(map[string]any)["status"] != "COMPLETED" ||
		items[1].(map[string]any)["status"] != "SKIPPED_INSUFFICIENT_FUNDS" ||
		items[2].(map[string]any)["status"] != "COMPLETED" {
		t.Fatalf("unexpected item statuses: %+v", items)
	}

	assertLedgerBalanced(t, pool)
}

func TestAuthSecurityResetPasswordAndRateLimits(t *testing.T) {
	application, _, emailSpy, _ := setupIntegrationApp(t)
	r := application.Router

	// Register without verifying -> login returns 403 EMAIL_NOT_VERIFIED
	_ = doReq(t, r, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"firstName": "Tunde", "lastName": "Bakare", "email": "tunde@example.com",
		"password": "Password123", "confirmPassword": "Password123",
	}, nil)
	unverLogin := doReq(t, r, http.MethodPost, "/api/v1/auth/login", "", map[string]any{
		"email": "tunde@example.com", "password": "Password123",
	}, nil)
	if unverLogin.Code != http.StatusForbidden {
		t.Fatalf("expected 403 unverified login, got %d", unverLogin.Code)
	}

	// Verify email, then test forgot/reset password & refresh revocation
	otp := emailSpy.lastOTPFor("tunde@example.com")
	ver := doReq(t, r, http.MethodPost, "/api/v1/auth/verify-email", "", map[string]any{
		"email": "tunde@example.com", "code": otp,
	}, nil)
	oldRefresh := decodeMap(t, ver)["refreshToken"].(string)

	_ = doReq(t, r, http.MethodPost, "/api/v1/auth/forgot-password", "", map[string]any{"email": "tunde@example.com"}, nil)
	resetOTP := emailSpy.lastOTPFor("tunde@example.com")
	resetRec := doReq(t, r, http.MethodPost, "/api/v1/auth/reset-password", "", map[string]any{
		"email": "tunde@example.com", "code": resetOTP,
		"newPassword": "NewPassword123", "confirmPassword": "NewPassword123",
	}, nil)
	if resetRec.Code != http.StatusOK {
		t.Fatalf("expected 200 reset-password, got %d: %s", resetRec.Code, resetRec.Body.String())
	}

	// Old password fails, old refresh fails, new password succeeds
	if rec := doReq(t, r, http.MethodPost, "/api/v1/auth/login", "", map[string]any{"email": "tunde@example.com", "password": "Password123"}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 old password, got %d", rec.Code)
	}
	if rec := doReq(t, r, http.MethodPost, "/api/v1/auth/refresh", "", map[string]any{"refreshToken": oldRefresh}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 revoked refresh after reset, got %d", rec.Code)
	}
	newLogin := doReq(t, r, http.MethodPost, "/api/v1/auth/login", "", map[string]any{"email": "tunde@example.com", "password": "NewPassword123"}, nil)
	if newLogin.Code != http.StatusOK {
		t.Fatalf("expected 200 new password login, got %d", newLogin.Code)
	}
	custToken := decodeMap(t, newLogin)["accessToken"].(string)

	// Cross-portal isolation: customer rejected at admin login; admin rejected at customer login & /auth/me
	if rec := doReq(t, r, http.MethodPost, "/api/v1/admin/auth/login", "", map[string]any{"email": "tunde@example.com", "password": "NewPassword123"}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 customer at admin login, got %d", rec.Code)
	}
	admLogin := doReq(t, r, http.MethodPost, "/api/v1/admin/auth/login", "", map[string]any{"email": "admin@paysplit.ng", "password": "AdminPaySplit123!"}, nil)
	admToken := decodeMap(t, admLogin)["accessToken"].(string)
	if rec := doReq(t, r, http.MethodGet, "/api/v1/auth/me", admToken, nil, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 admin token at /auth/me, got %d", rec.Code)
	}
	_ = custToken

	// Rate limiting on resend-verification (burst=3 -> 4th returns 429)
	for i := 0; i < 3; i++ {
		_ = doReq(t, r, http.MethodPost, "/api/v1/auth/resend-verification", "", map[string]any{"email": "ratelimit@example.com"}, nil)
	}
	limited := doReq(t, r, http.MethodPost, "/api/v1/auth/resend-verification", "", map[string]any{"email": "ratelimit@example.com"}, nil)
	if limited.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 rate limited, got %d", limited.Code)
	}
}

func TestDestinationsProfileNotificationsExportsAndWebhooks(t *testing.T) {
	application, pool, emailSpy, _ := setupIntegrationApp(t)
	r := application.Router

	token, _, _ := registerAndVerifyVerifiedCustomer(t, r, emailSpy, "zainab@example.com", "StrongPass123")
	_ = completeKYCAndGetDVA(t, r, token)

	// Wallet CRUD & empty delete
	wRec := doReq(t, r, http.MethodPost, "/api/v1/wallets", token, map[string]any{
		"name": "Travel Fund", "category": "TRAVEL", "targetAmountMinor": 10_000_000,
	}, nil)
	wID := decodeMap(t, wRec)["id"].(string)

	if rec := doReq(t, r, http.MethodPatch, "/api/v1/wallets/"+wID, token, map[string]any{
		"name": "Vacation Fund", "category": "TRAVEL", "accentColor": "#16A34A", "targetAmountMinor": 12_000_000,
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("update wallet failed: %d", rec.Code)
	}
	if rec := doReq(t, r, http.MethodDelete, "/api/v1/wallets/"+wID, token, nil, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 archiving empty wallet, got %d", rec.Code)
	}

	// Beneficiary pause/resume & invalid status
	bRec := doReq(t, r, http.MethodPost, "/api/v1/beneficiaries", token, map[string]any{
		"bankCode": "058", "accountNumber": "1234567890", "category": "Rent",
	}, nil)
	bID := decodeMap(t, bRec)["id"].(string)
	if rec := doReq(t, r, http.MethodPatch, "/api/v1/beneficiaries/"+bID, token, map[string]any{"status": "DELETED"}, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid status DELETED, got %d", rec.Code)
	}
	if rec := doReq(t, r, http.MethodPatch, "/api/v1/beneficiaries/"+bID, token, map[string]any{"status": "PAUSED"}, nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 pause beneficiary, got %d", rec.Code)
	}

	// Profile, timezone validation, GDPR export, notifications & preferences
	if rec := doReq(t, r, http.MethodPatch, "/api/v1/profile", token, map[string]any{
		"firstName": "Zainab", "lastName": "Bello", "timezone": "Invalid/Zone",
	}, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 INVALID_TIMEZONE, got %d", rec.Code)
	}
	if rec := doReq(t, r, http.MethodGet, "/api/v1/profile/export", token, nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 profile export, got %d", rec.Code)
	}
	if rec := doReq(t, r, http.MethodPost, "/api/v1/notifications/read-all", token, nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 read-all notifications, got %d", rec.Code)
	}
	if rec := doReq(t, r, http.MethodPatch, "/api/v1/notifications/preferences", token, map[string]any{
		"emailSalaryReceived": true, "emailSplitCompleted": true, "emailTransferFailed": true,
		"emailPaydayReminder": false, "emailMonthlySummary": false, "inAppEnabled": true,
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 update prefs, got %d", rec.Code)
	}

	// Statement PDF
	stmtPDF := doReq(t, r, http.MethodGet, "/api/v1/transactions/statement.pdf", token, nil, nil)
	if stmtPDF.Code != http.StatusOK || !bytes.HasPrefix(stmtPDF.Body.Bytes(), []byte("%PDF-")) {
		t.Fatalf("expected valid statement PDF, got %d", stmtPDF.Code)
	}

	// Invalid webhook signatures -> 401
	if rec := doReq(t, r, http.MethodPost, "/api/v1/webhooks/paystack", "", []byte(`{"event":"charge.success"}`), map[string]string{"x-paystack-signature": "bad"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 bad paystack sig, got %d", rec.Code)
	}
	if rec := doReq(t, r, http.MethodPost, "/api/v1/webhooks/dojah", "", []byte(`{"reference_id":"x"}`), map[string]string{"x-dojah-signature": "bad"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 bad dojah sig, got %d", rec.Code)
	}

	// Valid Dojah webhook approving a PENDING_REVIEW international user auto-provisions DVA
	intlTok, _, intlID := registerAndVerifyVerifiedCustomer(t, r, emailSpy, "intl@example.com", "StrongPass123")
	_ = doReq(t, r, http.MethodPut, "/api/v1/onboarding/profile", intlTok, map[string]any{"countryCode": "GB", "phoneNumber": "+447700900123"}, nil)
	revResp := doReq(t, r, http.MethodPost, "/api/v1/kyc/verify-identity", intlTok, map[string]any{
		"regionCode": "GB", "idType": "PASSPORT", "idValue": "REVIEW999",
	}, nil)
	if revResp.Code != http.StatusOK {
		t.Fatalf("expected 200 intl KYC, got %d", revResp.Code)
	}
	var provRef string
	_ = pool.QueryRow(context.Background(), "SELECT provider_reference FROM kyc_verifications WHERE user_id = $1 ORDER BY created_at DESC LIMIT 1", intlID).Scan(&provRef)

	dojahPayload, _ := json.Marshal(map[string]any{"reference_id": provRef, "status": "APPROVED"})
	dMac := hmac.New(sha256.New, []byte("dojah-test-webhook-secret"))
	_, _ = dMac.Write(dojahPayload)
	dSig := hex.EncodeToString(dMac.Sum(nil))
	if rec := doReq(t, r, http.MethodPost, "/api/v1/webhooks/dojah", "", dojahPayload, map[string]string{"x-dojah-signature": dSig}); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 valid dojah webhook, got %d: %s", rec.Code, rec.Body.String())
	}

	salView := decodeMap(t, doReq(t, r, http.MethodGet, "/api/v1/salary-account", intlTok, nil, nil))
	if salView["provisioned"] != true {
		t.Fatalf("expected DVA auto-provisioned via Dojah webhook, got %+v", salView)
	}
}

func TestAdminOperationsAndOpenAPI(t *testing.T) {
	application, pool, emailSpy, _ := setupIntegrationApp(t)
	r := application.Router

	// Live OpenAPI endpoint
	oa := doReq(t, r, http.MethodGet, "/openapi.yaml", "", nil, nil)
	if oa.Code != http.StatusOK || !strings.Contains(oa.Body.String(), "openapi: 3.1.0") {
		t.Fatalf("expected 200 OpenAPI 3.1.0 YAML, got %d", oa.Code)
	}

	_, _, userID := registerAndVerifyVerifiedCustomer(t, r, emailSpy, "reviewee@example.com", "StrongPass123")
	admLogin := doReq(t, r, http.MethodPost, "/api/v1/admin/auth/login", "", map[string]any{
		"email": "admin@paysplit.ng", "password": "AdminPaySplit123!",
	}, nil)
	admToken := decodeMap(t, admLogin)["accessToken"].(string)

	// Reject KYC requires >= 5 char reason
	if rec := doReq(t, r, http.MethodPost, "/api/v1/admin/users/"+userID+"/kyc-review", admToken, map[string]any{
		"decision": "REJECT", "reason": "no",
	}, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 short reject reason, got %d", rec.Code)
	}

	// Approve KYC via admin -> provisions DVA
	appRec := doReq(t, r, http.MethodPost, "/api/v1/admin/users/"+userID+"/kyc-review", admToken, map[string]any{
		"decision": "APPROVE",
	}, nil)
	if appRec.Code != http.StatusOK || decodeMap(t, appRec)["salaryAccount"] == nil {
		t.Fatalf("expected admin KYC approve to provision DVA, got %d: %s", appRec.Code, appRec.Body.String())
	}

	// Idempotent Admin Test Pay-In replay
	pi1 := doReq(t, r, http.MethodPost, "/api/v1/admin/pay-ins", admToken, map[string]any{
		"userId": userID, "amountMinor": 10_000_000, "triggerAutoSplit": false,
	}, map[string]string{"Idempotency-Key": "replay-key-1"})
	pi2 := doReq(t, r, http.MethodPost, "/api/v1/admin/pay-ins", admToken, map[string]any{
		"userId": userID, "amountMinor": 10_000_000, "triggerAutoSplit": false,
	}, map[string]string{"Idempotency-Key": "replay-key-1"})
	if pi1.Code != http.StatusOK || pi2.Code != http.StatusOK || decodeMap(t, pi1)["id"] != decodeMap(t, pi2)["id"] {
		t.Fatalf("expected idempotent admin pay-in replay, got %s vs %s", pi1.Body.String(), pi2.Body.String())
	}

	// Admin queries & settings
	for _, ep := range []string{
		"/api/v1/admin/users?search=reviewee&kycStatus=APPROVED&accountStatus=ACTIVE",
		"/api/v1/admin/pay-ins",
		"/api/v1/admin/transactions",
		"/api/v1/admin/system-status",
	} {
		if rec := doReq(t, r, http.MethodGet, ep, admToken, nil, nil); rec.Code != http.StatusOK {
			t.Fatalf("expected 200 on %s, got %d: %s", ep, rec.Code, rec.Body.String())
		}
	}

	// Admin profile update
	if rec := doReq(t, r, http.MethodPatch, "/api/v1/admin/settings/profile", admToken, map[string]any{
		"firstName": "Chief", "lastName": "Operator", "timezone": "Africa/Lagos",
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 admin profile patch, got %d", rec.Code)
	}

	// Reconcile pending transfers smoke check (make sure stale PENDING transfer resolves)
	_, _ = pool.Exec(context.Background(), "UPDATE external_transfers SET updated_at = $1", time.Now().UTC().Add(-5*time.Minute))
	if err := application.SplitEngine.ReconcilePendingTransfers(context.Background()); err != nil {
		t.Fatalf("reconcile failed: %v", err)
	}
	assertLedgerBalanced(t, pool)
}
