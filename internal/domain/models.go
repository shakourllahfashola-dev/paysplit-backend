package domain

import (
	"time"

	"github.com/google/uuid"
	"github.com/shakourllahfashola-dev/paysplit-backend/internal/domain/money"
)

type UserRole string

const (
	RoleCustomer UserRole = "CUSTOMER"
	RoleAdmin    UserRole = "ADMIN"
)

type KYCStatus string

const (
	KYCNotStarted            KYCStatus = "NOT_STARTED"
	KYCInProgress            KYCStatus = "IN_PROGRESS"
	KYCPendingReview         KYCStatus = "PENDING_REVIEW"
	KYCActionRequired        KYCStatus = "ACTION_REQUIRED"
	KYCApproved              KYCStatus = "APPROVED"
	KYCRejected              KYCStatus = "REJECTED"
	KYCReVerificationReq     KYCStatus = "RE_VERIFICATION_REQUIRED"
)

type KYCIdType string

const (
	IDTypeBVN            KYCIdType = "BVN"
	IDTypeNIN            KYCIdType = "NIN"
	IDTypePassport       KYCIdType = "PASSPORT"
	IDTypeDriversLicense KYCIdType = "DRIVERS_LICENSE"
)

type SalaryAccountStatus string

const (
	SalaryAccountPending   SalaryAccountStatus = "PENDING"
	SalaryAccountActive    SalaryAccountStatus = "ACTIVE"
	SalaryAccountSuspended SalaryAccountStatus = "SUSPENDED"
)

type LedgerAccountType string

const (
	LedgerProviderSettlement LedgerAccountType = "PROVIDER_SETTLEMENT"
	LedgerUserSalary         LedgerAccountType = "USER_SALARY"
	LedgerUserWallet         LedgerAccountType = "USER_WALLET"
	LedgerUserPendingPayout  LedgerAccountType = "USER_PENDING_PAYOUT"
	LedgerPayoutClearing     LedgerAccountType = "PAYOUT_CLEARING"
	LedgerPlatformFee        LedgerAccountType = "PLATFORM_FEE"
)

type LedgerDirection string

const (
	DirectionDebit  LedgerDirection = "DEBIT"
	DirectionCredit LedgerDirection = "CREDIT"
)

type LedgerTransactionType string

const (
	TxSalaryDeposit      LedgerTransactionType = "SALARY_DEPOSIT"
	TxSplitAllocation    LedgerTransactionType = "SPLIT_ALLOCATION"
	TxSplitPayoutHold    LedgerTransactionType = "SPLIT_PAYOUT_HOLD"
	TxSplitPayoutSettled LedgerTransactionType = "SPLIT_PAYOUT_SETTLED"
	TxSplitPayoutReverse LedgerTransactionType = "SPLIT_PAYOUT_REVERSED"
	TxWalletMoveToSalary LedgerTransactionType = "WALLET_MOVE_TO_SALARY"
	TxManualAdjustment   LedgerTransactionType = "MANUAL_ADJUSTMENT"
)

type WalletCategory string

const (
	WalletSavings    WalletCategory = "SAVINGS"
	WalletEmergency  WalletCategory = "EMERGENCY"
	WalletRent       WalletCategory = "RENT"
	WalletBills      WalletCategory = "BILLS"
	WalletEducation  WalletCategory = "EDUCATION"
	WalletTravel     WalletCategory = "TRAVEL"
	WalletInvestment WalletCategory = "INVESTMENT"
	WalletOther      WalletCategory = "OTHER"
)

func ValidWalletCategory(c string) bool {
	switch WalletCategory(c) {
	case WalletSavings, WalletEmergency, WalletRent, WalletBills,
		WalletEducation, WalletTravel, WalletInvestment, WalletOther:
		return true
	default:
		return false
	}
}

type BeneficiaryStatus string

const (
	BeneficiaryActive  BeneficiaryStatus = "ACTIVE"
	BeneficiaryPaused  BeneficiaryStatus = "PAUSED"
	BeneficiaryDeleted BeneficiaryStatus = "DELETED"
)

type DestinationType string

const (
	DestWallet      DestinationType = "WALLET"
	DestBeneficiary DestinationType = "BENEFICIARY"
)

type AllocationType string

const (
	AllocFixed      AllocationType = "FIXED"
	AllocPercentage AllocationType = "PERCENTAGE"
)

type SplitRuleStatus string

const (
	RuleDraft  SplitRuleStatus = "DRAFT"
	RuleActive SplitRuleStatus = "ACTIVE"
	RulePaused SplitRuleStatus = "PAUSED"
)

type SalaryDepositStatus string

const (
	DepositConfirmed          SalaryDepositStatus = "CONFIRMED"
	DepositPartiallyAllocated SalaryDepositStatus = "PARTIALLY_ALLOCATED"
	DepositAllocated          SalaryDepositStatus = "ALLOCATED"
)

type SplitTriggerType string

const (
	TriggerAutomaticPayIn SplitTriggerType = "AUTOMATIC_PAYIN"
	TriggerManualRunNow   SplitTriggerType = "MANUAL_RUN_NOW"
)

type SplitExecutionStatus string

const (
	ExecPending            SplitExecutionStatus = "PENDING"
	ExecInProgress         SplitExecutionStatus = "IN_PROGRESS"
	ExecCompleted          SplitExecutionStatus = "COMPLETED"
	ExecPartiallyCompleted SplitExecutionStatus = "PARTIALLY_COMPLETED"
	ExecFailed             SplitExecutionStatus = "FAILED"
)

type SplitItemStatus string

const (
	ItemCompleted                SplitItemStatus = "COMPLETED"
	ItemPendingTransfer          SplitItemStatus = "PENDING_TRANSFER"
	ItemRetrying                 SplitItemStatus = "RETRYING"
	ItemSkippedInsufficientFunds SplitItemStatus = "SKIPPED_INSUFFICIENT_FUNDS"
	ItemFailed                   SplitItemStatus = "FAILED"
	ItemReversed                 SplitItemStatus = "REVERSED"
)

type TransferStatus string

const (
	TransferInitiated TransferStatus = "INITIATED"
	TransferPending   TransferStatus = "PENDING"
	TransferRetrying  TransferStatus = "RETRYING"
	TransferSuccess   TransferStatus = "SUCCESS"
	TransferFailed    TransferStatus = "FAILED"
	TransferReversed  TransferStatus = "REVERSED"
)

func (s TransferStatus) IsTerminal() bool {
	return s == TransferSuccess || s == TransferFailed || s == TransferReversed
}

type WebhookStatus string

const (
	WebhookReceived  WebhookStatus = "RECEIVED"
	WebhookProcessed WebhookStatus = "PROCESSED"
	WebhookIgnored   WebhookStatus = "IGNORED"
	WebhookFailed    WebhookStatus = "FAILED"
)

type User struct {
	ID              uuid.UUID
	Email           string
	PasswordHash    string
	FirstName       string
	LastName        string
	PhoneNumber     *string
	CountryCode     *string
	Role            UserRole
	EmailVerified   bool
	EmailVerifiedAt *time.Time
	KYCStatus       KYCStatus
	Active          bool
	CurrencyCode    string
	Timezone        string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type OTPToken struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	CodeHash  string
	ExpiresAt time.Time
	UsedAt    *time.Time
	Attempts  int
	CreatedAt time.Time
}

type RefreshToken struct {
	ID           uuid.UUID
	UserID       uuid.UUID
	FamilyID     uuid.UUID
	TokenHash    string
	RememberMe   bool
	ExpiresAt    time.Time
	RevokedAt    *time.Time
	ReplacedByID *uuid.UUID
	UserAgent    *string
	IPAddress    *string
	CreatedAt    time.Time
}

type KYCVerification struct {
	ID                uuid.UUID
	UserID            uuid.UUID
	RegionCode        string
	ProviderName      string
	IDType            KYCIdType
	IDMasked          string
	IDHash            string
	ProviderReference *string
	Status            KYCStatus
	LivenessPassed    bool
	LivenessReference *string
	FailureReason     *string
	VerifiedAt        *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type SalaryAccount struct {
	ID                   uuid.UUID
	UserID               uuid.UUID
	ProviderName         string
	ProviderCustomerCode *string
	ProviderAccountID    *string
	BankName             string
	AccountNumber        string
	AccountName          string
	CurrencyCode         string
	Status               SalaryAccountStatus
	EmployerName         *string
	ExpectedSalaryMinor  *money.MinorUnits
	ExpectedSalaryDay    *int16
	ProvisionedAt        *time.Time
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

type LedgerAccount struct {
	ID            uuid.UUID
	UserID        *uuid.UUID
	AccountType   LedgerAccountType
	ReferenceID   *uuid.UUID
	CurrencyCode  string
	AllowNegative bool
	CreatedAt     time.Time
}

type LedgerTransaction struct {
	ID              uuid.UUID
	IdempotencyKey  string
	TransactionType LedgerTransactionType
	Description     string
	ReferenceCode   string
	Metadata        map[string]any
	CreatedAt       time.Time
}

type LedgerEntry struct {
	ID            uuid.UUID
	TransactionID uuid.UUID
	AccountID     uuid.UUID
	Direction     LedgerDirection
	AmountMinor   money.MinorUnits
	CurrencyCode  string
	CreatedAt     time.Time
}

type Wallet struct {
	ID                uuid.UUID
	UserID            uuid.UUID
	Name              string
	Category          WalletCategory
	Description       *string
	AccentColor       string
	TargetAmountMinor *money.MinorUnits
	LedgerAccountID   uuid.UUID
	Archived          bool
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type Beneficiary struct {
	ID                    uuid.UUID
	UserID                uuid.UUID
	Name                  string
	BankCode              string
	BankName              string
	AccountNumber         string
	AccountName           string
	Category              string
	Narration             *string
	ProviderRecipientCode *string
	Status                BeneficiaryStatus
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

type SplitRule struct {
	ID               uuid.UUID
	UserID           uuid.UUID
	Name             string
	DestinationType  DestinationType
	DestinationID    uuid.UUID
	AllocationType   AllocationType
	FixedAmountMinor *money.MinorUnits
	PercentageBPS    *money.BasisPoints
	Priority         int16
	Status           SplitRuleStatus
	CurrencyCode     string
	CreatedAt        time.Time
	UpdatedAt        time.Time
	DeletedAt        *time.Time
}

type SalaryDeposit struct {
	ID                     uuid.UUID
	UserID                 uuid.UUID
	SalaryAccountID        uuid.UUID
	ProviderName           string
	ProviderReference      string
	SenderName             string
	AmountMinor            money.MinorUnits
	UnallocatedAmountMinor money.MinorUnits
	CurrencyCode           string
	LedgerTransactionID    uuid.UUID
	Status                 SalaryDepositStatus
	ReceivedAt             time.Time
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

type SplitExecution struct {
	ID                   uuid.UUID
	UserID               uuid.UUID
	SalaryDepositID      uuid.UUID
	TriggerType          SplitTriggerType
	IdempotencyKey       string
	BaseSalaryMinor      money.MinorUnits
	AvailableBeforeMinor money.MinorUnits
	TotalAllocatedMinor  money.MinorUnits
	RemainderMinor       money.MinorUnits
	CurrencyCode         string
	Status               SplitExecutionStatus
	FailureReason        *string
	StartedAt            time.Time
	CompletedAt          *time.Time
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

type SplitExecutionItem struct {
	ID                            uuid.UUID
	ExecutionID                   uuid.UUID
	SplitRuleID                   *uuid.UUID
	RuleNameSnapshot              string
	DestinationType               DestinationType
	DestinationID                 uuid.UUID
	DestinationNameSnapshot       string
	DestinationSubtitleSnapshot   string
	AllocationTypeSnapshot        AllocationType
	AllocationValueSnapshot       int64
	PrioritySnapshot              int16
	RequestedAmountMinor          money.MinorUnits
	AllocatedAmountMinor          money.MinorUnits
	AvailableAtEvaluationMinor    money.MinorUnits
	CurrencyCode                  string
	Status                        SplitItemStatus
	SkipOrFailureReason           *string
	LedgerTransactionID           *uuid.UUID
	SettlementLedgerTransactionID *uuid.UUID
	CreatedAt                     time.Time
	UpdatedAt                     time.Time
}

type ExternalTransfer struct {
	ID                       uuid.UUID
	UserID                   uuid.UUID
	ExecutionID              uuid.UUID
	ExecutionItemID          uuid.UUID
	BeneficiaryID            uuid.UUID
	IdempotencyKey           string
	ProviderName             string
	ProviderReference        *string
	BankCode                 string
	BankName                 string
	AccountNumberSnapshot    string
	AccountNameSnapshot      string
	Narration                *string
	AmountMinor              money.MinorUnits
	CurrencyCode             string
	Status                   TransferStatus
	AttemptCount             int
	GatewayMessage           *string
	HoldLedgerTransactionID  uuid.UUID
	FinalLedgerTransactionID *uuid.UUID
	LastCheckedAt            *time.Time
	SettledAt                *time.Time
	CreatedAt                time.Time
	UpdatedAt                time.Time
}

type WebhookEvent struct {
	ID              uuid.UUID
	Provider        string
	ProviderEventID string
	EventType       string
	PayloadHash     string
	RawPayload      []byte
	Status          WebhookStatus
	ErrorMessage    *string
	ReceivedAt      time.Time
	ProcessedAt     *time.Time
}

type Notification struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	Type      string
	Title     string
	Message   string
	ActionURL *string
	Metadata  map[string]any
	ReadAt    *time.Time
	CreatedAt time.Time
}

type NotificationPreference struct {
	UserID              uuid.UUID
	EmailSalaryReceived bool
	EmailSplitCompleted bool
	EmailTransferFailed bool
	EmailPaydayReminder bool
	EmailMonthlySummary bool
	InAppEnabled        bool
	UpdatedAt           time.Time
}

type AdminTestPayIn struct {
	ID                uuid.UUID
	AdminUserID       uuid.UUID
	TargetUserID      uuid.UUID
	SalaryAccountID   uuid.UUID
	SalaryDepositID   uuid.UUID
	SplitExecutionID  *uuid.UUID
	IdempotencyKey    string
	ProviderReference string
	SenderName        string
	AmountMinor       money.MinorUnits
	CurrencyCode      string
	TriggerAutoSplit  bool
	Status            string
	Notes             *string
	CreatedAt         time.Time
}

type AuditLog struct {
	ID         uuid.UUID
	ActorID    *uuid.UUID
	ActorRole  string
	Action     string
	EntityType string
	EntityID   string
	Metadata   map[string]any
	IPAddress  *string
	UserAgent  *string
	CreatedAt  time.Time
}
