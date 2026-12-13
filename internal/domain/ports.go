package domain

import (
	"context"

	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
)

type BankInfo struct {
	Code string `json:"code"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type ResolvedBankAccount struct {
	BankCode      string `json:"bankCode"`
	BankName      string `json:"bankName"`
	AccountNumber string `json:"accountNumber"`
	AccountName   string `json:"accountName"`
}

type VirtualAccountResult struct {
	ProviderName         string
	ProviderCustomerCode string
	ProviderAccountID    string
	BankName             string
	AccountNumber        string
	AccountName          string
	CurrencyCode         string
}

type TransferRequest struct {
	IdempotencyReference string
	RecipientCode        string
	BankCode             string
	AccountNumber        string
	AccountName          string
	AmountMinor          money.MinorUnits
	CurrencyCode         string
	Narration            string
}

type TransferResult struct {
	Status            TransferStatus
	ProviderReference string
	RecipientCode     string
	GatewayMessage    string
}

// PaymentGateway abstracts virtual account creation, Nigerian NUBAN lookup, and outward payouts.
type PaymentGateway interface {
	IsConfigured() bool
	ProvisionVirtualAccount(ctx context.Context, userID uuid.UUID, email, firstName, lastName, phone string) (VirtualAccountResult, error)
	ListBanks(ctx context.Context, country string) ([]BankInfo, error)
	ResolveBankAccount(ctx context.Context, bankCode, accountNumber string) (ResolvedBankAccount, error)
	InitiateTransfer(ctx context.Context, req TransferRequest) (TransferResult, error)
	GetTransferStatus(ctx context.Context, idempotencyReference string) (TransferResult, error)
}

type IdentityCheckRequest struct {
	UserID     uuid.UUID
	RegionCode string
	IDType     KYCIdType
	IDValue    string
	FirstName  string
	LastName   string
}

type IdentityCheckResult struct {
	ProviderName      string
	ProviderReference string
	Status            KYCStatus
	FailureReason     string
}

type LivenessCheckRequest struct {
	UserID            uuid.UUID
	RegionCode        string
	SelfieBase64      string
	ProviderReference string
}

type LivenessCheckResult struct {
	ProviderName      string
	LivenessReference string
	Passed            bool
	Status            KYCStatus
	FailureReason     string
}

// KYCVerifier abstracts regional identity and biometric liveness checks.
type KYCVerifier interface {
	IsConfigured(regionCode string) bool
	VerifyIdentity(ctx context.Context, req IdentityCheckRequest) (IdentityCheckResult, error)
	VerifyLiveness(ctx context.Context, req LivenessCheckRequest) (LivenessCheckResult, error)
}

type EmailMessage struct {
	To       string
	Subject  string
	HTMLBody string
	TextBody string
	Category string
}

// EmailSender abstracts transactional email delivery (Brevo/Resend/log fallback).
type EmailSender interface {
	IsConfigured() bool
	ProviderName() string
	Send(ctx context.Context, msg EmailMessage) error
}
