package paystack

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/config"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/platform/problem"
)

// Client implements domain.PaymentGateway against Paystack's REST API with test-mode sandboxing.
type Client struct {
	baseURL    string
	secretKey  string
	httpClient *http.Client
}

// NewClient constructs a Paystack payment adapter.
func NewClient(cfg config.PaystackConfig, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	if baseURL == "" {
		baseURL = "https://api.paystack.co"
	}
	return &Client{
		baseURL:    baseURL,
		secretKey:  strings.TrimSpace(cfg.SecretKey),
		httpClient: httpClient,
	}
}

func (c *Client) IsConfigured() bool {
	return c.secretKey != "" && !strings.Contains(c.secretKey, "placeholder")
}

func (c *Client) isTestKey() bool {
	return strings.HasPrefix(c.secretKey, "sk_test_")
}

func (c *Client) ProvisionVirtualAccount(
	ctx context.Context,
	userID uuid.UUID,
	email, firstName, lastName, phone string,
) (domain.VirtualAccountResult, error) {
	fullName := strings.TrimSpace(firstName + " " + lastName)
	if !c.IsConfigured() {
		return sandboxVirtualAccount(userID, fullName), nil
	}

	custPayload := map[string]any{
		"email":      email,
		"first_name": firstName,
		"last_name":  lastName,
	}
	if strings.TrimSpace(phone) != "" {
		custPayload["phone"] = phone
	}

	var custResp struct {
		Status bool `json:"status"`
		Data   struct {
			CustomerCode string `json:"customer_code"`
		} `json:"data"`
	}
	statusCode, err := c.doJSON(ctx, http.MethodPost, "/customer", custPayload, &custResp)
	if err != nil || !custResp.Status || custResp.Data.CustomerCode == "" {
		if c.isTestKey() && (statusCode == 400 || statusCode == 403 || statusCode == 0) {
			return sandboxVirtualAccount(userID, fullName), nil
		}
		return domain.VirtualAccountResult{}, problem.ServiceUnavailable("PAYMENT_PROVIDER_UNAVAILABLE", "Unable to provision salary collection account.")
	}

	dvaPayload := map[string]any{
		"customer":       custResp.Data.CustomerCode,
		"preferred_bank": "wema-bank",
	}
	var dvaResp struct {
		Status bool `json:"status"`
		Data   struct {
			ID            any    `json:"id"`
			AccountNumber string `json:"account_number"`
			AccountName   string `json:"account_name"`
			Currency      string `json:"currency"`
			Bank          struct {
				Name string `json:"name"`
			} `json:"bank"`
		} `json:"data"`
	}
	dvaCode, err := c.doJSON(ctx, http.MethodPost, "/dedicated_account", dvaPayload, &dvaResp)
	if err != nil || !dvaResp.Status || dvaResp.Data.AccountNumber == "" {
		if c.isTestKey() && (dvaCode == 400 || dvaCode == 403) {
			res := sandboxVirtualAccount(userID, fullName)
			res.ProviderCustomerCode = custResp.Data.CustomerCode
			return res, nil
		}
		return domain.VirtualAccountResult{}, problem.ServiceUnavailable("PAYMENT_PROVIDER_UNAVAILABLE", "Unable to assign dedicated virtual account right now.")
	}

	currency := strings.TrimSpace(dvaResp.Data.Currency)
	if currency == "" {
		currency = "NGN"
	}
	bankName := strings.TrimSpace(dvaResp.Data.Bank.Name)
	if bankName == "" {
		bankName = "Wema Bank"
	}
	accName := strings.TrimSpace(dvaResp.Data.AccountName)
	if accName == "" {
		accName = "PAYSPLIT / " + strings.ToUpper(fullName)
	}

	return domain.VirtualAccountResult{
		ProviderName:         "PAYSTACK",
		ProviderCustomerCode: custResp.Data.CustomerCode,
		ProviderAccountID:    fmt.Sprintf("%v", dvaResp.Data.ID),
		BankName:             bankName,
		AccountNumber:        dvaResp.Data.AccountNumber,
		AccountName:          accName,
		CurrencyCode:         currency,
	}, nil
}

func (c *Client) ListBanks(ctx context.Context, country string) ([]domain.BankInfo, error) {
	if !c.IsConfigured() {
		return fallbackNigerianBanks(), nil
	}

	targetCountry := "nigeria"
	if strings.EqualFold(country, "GH") {
		targetCountry = "ghana"
	}
	path := fmt.Sprintf("/bank?country=%s&perPage=100", url.QueryEscape(targetCountry))

	var resp struct {
		Status bool `json:"status"`
		Data   []struct {
			Code string `json:"code"`
			Name string `json:"name"`
			Slug string `json:"slug"`
		} `json:"data"`
	}
	if _, err := c.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil || !resp.Status {
		if c.isTestKey() {
			return fallbackNigerianBanks(), nil
		}
		return nil, problem.ServiceUnavailable("PAYMENT_PROVIDER_UNAVAILABLE", "Unable to fetch bank directory right now.")
	}

	seen := make(map[string]struct{}, len(resp.Data)+1)
	banks := make([]domain.BankInfo, 0, len(resp.Data)+1)
	if c.isTestKey() {
		banks = append(banks, domain.BankInfo{Code: "001", Name: "Paystack Test Bank (Sandbox)", Slug: "paystack-test-bank"})
		seen["001"] = struct{}{}
	}
	for _, b := range resp.Data {
		code := strings.TrimSpace(b.Code)
		if code == "" {
			continue
		}
		if _, dup := seen[code]; dup {
			continue
		}
		seen[code] = struct{}{}
		banks = append(banks, domain.BankInfo{
			Code: code,
			Name: strings.TrimSpace(b.Name),
			Slug: strings.TrimSpace(b.Slug),
		})
	}
	return banks, nil
}

func (c *Client) ResolveBankAccount(ctx context.Context, bankCode, accountNumber string) (domain.ResolvedBankAccount, error) {
	if !c.IsConfigured() {
		return sandboxResolveBankAccount(bankCode, accountNumber)
	}

	path := fmt.Sprintf("/bank/resolve?account_number=%s&bank_code=%s",
		url.QueryEscape(accountNumber), url.QueryEscape(bankCode))

	var resp struct {
		Status  bool   `json:"status"`
		Message string `json:"message"`
		Data    struct {
			AccountNumber string `json:"account_number"`
			AccountName   string `json:"account_name"`
		} `json:"data"`
	}
	statusCode, err := c.doJSON(ctx, http.MethodGet, path, nil, &resp)
	if err != nil {
		if c.isTestKey() && bankCode == "001" {
			return sandboxResolveBankAccount(bankCode, accountNumber)
		}
		return domain.ResolvedBankAccount{}, problem.ServiceUnavailable("PAYMENT_PROVIDER_UNAVAILABLE", "Bank lookup service is temporarily unavailable.")
	}
	if !resp.Status || strings.TrimSpace(resp.Data.AccountName) == "" {
		if statusCode == 422 || statusCode == 400 {
			return domain.ResolvedBankAccount{}, problem.Unprocessable("BANK_ACCOUNT_RESOLUTION_FAILED", "Could not resolve that bank account number. Please verify the bank and 10-digit account number.")
		}
		return domain.ResolvedBankAccount{}, problem.Unprocessable("BANK_ACCOUNT_RESOLUTION_FAILED", "Account resolution failed.")
	}

	return domain.ResolvedBankAccount{
		BankCode:      bankCode,
		BankName:      lookupBankName(bankCode),
		AccountNumber: resp.Data.AccountNumber,
		AccountName:   resp.Data.AccountName,
	}, nil
}

func (c *Client) InitiateTransfer(ctx context.Context, req domain.TransferRequest) (domain.TransferResult, error) {
	if !c.IsConfigured() || (c.isTestKey() && req.BankCode == "001") {
		return domain.TransferResult{
			Status:            domain.TransferSuccess,
			ProviderReference: "PSK-SANDBOX-" + req.IdempotencyReference,
			RecipientCode:     "RCP_SANDBOX_" + req.BankCode,
			GatewayMessage:    "Transfer simulated as completed in sandbox mode",
		}, nil
	}

	recipientCode := req.RecipientCode
	if recipientCode == "" {
		recPayload := map[string]any{
			"type":           "nuban",
			"name":           req.AccountName,
			"account_number": req.AccountNumber,
			"bank_code":      req.BankCode,
			"currency":       req.CurrencyCode,
		}
		var recResp struct {
			Status bool `json:"status"`
			Data   struct {
				RecipientCode string `json:"recipient_code"`
			} `json:"data"`
		}
		code, err := c.doJSON(ctx, http.MethodPost, "/transferrecipient", recPayload, &recResp)
		if err != nil || !recResp.Status || recResp.Data.RecipientCode == "" {
			if c.isTestKey() && (code == 400 || code == 403) {
				return domain.TransferResult{
					Status:            domain.TransferSuccess,
					ProviderReference: "PSK-SANDBOX-" + req.IdempotencyReference,
					RecipientCode:     "RCP_TEST_" + req.BankCode,
					GatewayMessage:    "Simulated test-mode success",
				}, nil
			}
			return domain.TransferResult{
				Status:         domain.TransferRetrying,
				GatewayMessage: "Failed to register transfer recipient with payment provider",
			}, nil
		}
		recipientCode = recResp.Data.RecipientCode
	}

	txPayload := map[string]any{
		"source":    "balance",
		"amount":    int64(req.AmountMinor),
		"recipient": recipientCode,
		"reason":    req.Narration,
		"reference": req.IdempotencyReference,
		"currency":  req.CurrencyCode,
	}
	var txResp struct {
		Status  bool   `json:"status"`
		Message string `json:"message"`
		Data    struct {
			TransferCode string `json:"transfer_code"`
			Reference    string `json:"reference"`
			Status       string `json:"status"`
		} `json:"data"`
	}
	code, err := c.doJSON(ctx, http.MethodPost, "/transfer", txPayload, &txResp)
	if err != nil {
		return domain.TransferResult{
			Status:         domain.TransferRetrying,
			RecipientCode:  recipientCode,
			GatewayMessage: "Temporary network error dispatching transfer",
		}, nil
	}
	if !txResp.Status {
		if c.isTestKey() && (code == 400 || code == 403) {
			return domain.TransferResult{
				Status:            domain.TransferSuccess,
				ProviderReference: "PSK-SANDBOX-" + req.IdempotencyReference,
				RecipientCode:     recipientCode,
				GatewayMessage:    "Simulated test-mode transfer completion",
			}, nil
		}
		return domain.TransferResult{
			Status:         domain.TransferFailed,
			RecipientCode:  recipientCode,
			GatewayMessage: txResp.Message,
		}, nil
	}

	ref := txResp.Data.Reference
	if ref == "" {
		ref = txResp.Data.TransferCode
	}
	return domain.TransferResult{
		Status:            mapPaystackTransferStatus(txResp.Data.Status),
		ProviderReference: ref,
		RecipientCode:     recipientCode,
		GatewayMessage:    txResp.Message,
	}, nil
}

func (c *Client) GetTransferStatus(ctx context.Context, idempotencyReference string) (domain.TransferResult, error) {
	if !c.IsConfigured() {
		return domain.TransferResult{
			Status:            domain.TransferSuccess,
			ProviderReference: "PSK-SANDBOX-" + idempotencyReference,
			GatewayMessage:    "Verified in sandbox mode",
		}, nil
	}

	var resp struct {
		Status  bool   `json:"status"`
		Message string `json:"message"`
		Data    struct {
			Reference string `json:"reference"`
			Status    string `json:"status"`
		} `json:"data"`
	}
	path := "/transfer/verify/" + url.PathEscape(idempotencyReference)
	code, err := c.doJSON(ctx, http.MethodGet, path, nil, &resp)
	if err != nil {
		return domain.TransferResult{Status: domain.TransferPending, GatewayMessage: "Transfer verification timed out"}, nil
	}
	if !resp.Status {
		if code == 404 {
			return domain.TransferResult{Status: domain.TransferPending, GatewayMessage: resp.Message}, nil
		}
		return domain.TransferResult{Status: domain.TransferPending, GatewayMessage: resp.Message}, nil
	}

	return domain.TransferResult{
		Status:            mapPaystackTransferStatus(resp.Data.Status),
		ProviderReference: resp.Data.Reference,
		GatewayMessage:    resp.Message,
	}, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, out any) (int, error) {
	var bodyReader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		bodyReader = bytes.NewReader(encoded)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.secretKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if out != nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, out)
	}
	return resp.StatusCode, nil
}

func sandboxVirtualAccount(userID uuid.UUID, fullName string) domain.VirtualAccountResult {
	sum := sha256.Sum256([]byte(userID.String()))
	num := binary.BigEndian.Uint64(sum[:8]) % 100_000_000
	acctNum := fmt.Sprintf("90%08d", num)
	return domain.VirtualAccountResult{
		ProviderName:         "PAYSTACK",
		ProviderCustomerCode: "CUS_SANDBOX_" + userID.String()[:8],
		ProviderAccountID:    "DVA_SANDBOX_" + userID.String()[:8],
		BankName:             "Wema Bank",
		AccountNumber:        acctNum,
		AccountName:          "PAYSPLIT / " + strings.ToUpper(strings.TrimSpace(fullName)),
		CurrencyCode:         "NGN",
	}
}

func sandboxResolveBankAccount(bankCode, accountNumber string) (domain.ResolvedBankAccount, error) {
	if accountNumber == "0000000000" {
		return domain.ResolvedBankAccount{}, problem.Unprocessable("BANK_ACCOUNT_RESOLUTION_FAILED", "Account number could not be resolved.")
	}
	return domain.ResolvedBankAccount{
		BankCode:      bankCode,
		BankName:      lookupBankName(bankCode),
		AccountNumber: accountNumber,
		AccountName:   "ADEKUNLE CHINEDUM OKAFOR",
	}, nil
}

func lookupBankName(code string) string {
	for _, b := range fallbackNigerianBanks() {
		if b.Code == code {
			return b.Name
		}
	}
	return "Nigerian Bank (" + code + ")"
}

func fallbackNigerianBanks() []domain.BankInfo {
	return []domain.BankInfo{
		{Code: "001", Name: "Paystack Test Bank (Sandbox)", Slug: "paystack-test-bank"},
		{Code: "044", Name: "Access Bank", Slug: "access-bank"},
		{Code: "058", Name: "Guaranty Trust Bank", Slug: "guaranty-trust-bank"},
		{Code: "057", Name: "Zenith Bank", Slug: "zenith-bank"},
		{Code: "033", Name: "United Bank for Africa", Slug: "united-bank-for-africa"},
		{Code: "011", Name: "First Bank of Nigeria", Slug: "first-bank-of-nigeria"},
		{Code: "035", Name: "Wema Bank", Slug: "wema-bank"},
		{Code: "50211", Name: "Kuda Bank", Slug: "kuda-bank"},
		{Code: "999992", Name: "OPay Digital Services", Slug: "paycom"},
		{Code: "999991", Name: "PalmPay", Slug: "palmpay"},
		{Code: "090267", Name: "Moniepoint MFB", Slug: "moniepoint-mfb-ng"},
	}
}

func mapPaystackTransferStatus(raw string) domain.TransferStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "success":
		return domain.TransferSuccess
	case "failed", "abandoned":
		return domain.TransferFailed
	case "reversed":
		return domain.TransferReversed
	default:
		return domain.TransferPending
	}
}
