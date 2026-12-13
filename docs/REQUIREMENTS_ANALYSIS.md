# PaySplit Requirements Analysis

This document defines the complete functional, validation, API, financial, security, accessibility, and UI state requirements for **PaySplit** (Go backend + Next.js frontend).

---

## 1. User Roles & Access Control

| Role | Portal Scope | Capabilities & Restrictions |
| :--- | :--- | :--- |
| **Anonymous Visitor** | Public Marketing & Auth (`/`, `/terms`, `/privacy`, `/login`, `/register`, `/verify-email`, `/forgot-password`, `/reset-password`) | View marketing landing page and legal terms; register, verify email OTP, log in, reset password. Cannot access customer portal or admin routes. |
| **Customer (`CUSTOMER`)** | Customer Portal (`/onboarding/*`, `/dashboard`, `/wallets/*`, `/beneficiaries/*`, `/split-rules`, `/split-history`, `/transactions`, `/settings`) | Pre-KYC users can complete onboarding/KYC, view dashboard setup checklist, transactions, notifications, and profile settings. Financial mutations (wallets, beneficiaries, split rules, manual split execution, bank resolution) require `kyc_status == APPROVED` and an `ACTIVE` salary account. Cannot access `/admin/*` or `/api/v1/admin/*`. |
| **Administrator (`ADMIN`)** | Isolated Admin Console (`/admin/*`) | Separate auth endpoints (`/api/v1/admin/auth/*`); cannot log into customer auth or hold customer portal tokens. View platform KPIs, search/inspect customers, approve/reject KYC, suspend/reactivate customers, simulate idempotent Test Salary Pay-Ins, audit global transactions and audit logs, monitor webhook/provider health, and manage admin profile/password. |
| **External Webhooks** | `/api/v1/webhooks/*` | Authenticated solely via constant-time HMAC signatures (`x-paystack-signature` HMAC-SHA512, `x-dojah-signature` HMAC-SHA256) and deduplicated by `(provider, provider_event_id)`. |

---

## 2. Functional Requirements by Domain

### 2.1 Authentication & Session Management (`FR-AUTH`)
1. **Customer Registration:** Require `firstName`, `lastName`, `email`, `password` (8–128 chars, >=1 uppercase, >=1 lowercase, >=1 digit), and matching `confirmPassword`. Hash passwords with BCrypt (cost 12). Return `409 EMAIL_ALREADY_EXISTS` on duplicate email. Send 6-digit numeric OTP (15-min TTL, SHA-256 hashed in DB, max 5 failed attempts).
2. **Email Verification & Resend:** Verify 6-digit OTP; mark `email_verified = true`, invalidate prior unused OTPs, and issue an authenticated session immediately (`accessToken` 15m JWT + `refreshToken` 7d opaque). Resend endpoint enforces anti-enumeration (always returns `200`) and rate limit (`3 req / 2 min`).
3. **Login & Portal Isolation:** Customer login rejects unverified emails (`403 EMAIL_NOT_VERIFIED`), suspended accounts (`401`/`403`), or `ADMIN` accounts. Admin login enforces `ADMIN` role. Supports `rememberMe: true` (30-day refresh TTL vs 7-day default).
4. **Refresh Token Rotation & Reuse Detection:** Rotating a refresh token revokes the old token (`replaced_by_id`), preserves the session `rememberMe` lifetime policy, and links the same `family_id`. Presenting an already-revoked token revokes the entire `family_id`, writes a `TOKEN_REFRESH_REUSE_DETECTED` audit log, and returns `401 INVALID_REFRESH_TOKEN`.
5. **Password Reset & Logout:** Forgot-password sends 6-digit OTP with anti-enumeration (`200`). Reset-password validates OTP + password policy, updates hash, and revokes all active refresh tokens. Logout revokes the supplied refresh token and clears BFF `HttpOnly` cookies regardless of upstream availability.
6. **Zero Browser Token Exposure:** Tokens are stored exclusively in same-origin `HttpOnly; Secure (prod); SameSite=Lax` cookies (`ps_session`, `ps_refresh` for customers; `ps_admin_session`, `ps_admin_refresh` for admins) managed by Next.js BFF Route Handlers.

### 2.2 Onboarding, KYC & Salary Account Provisioning (`FR-ONB`, `FR-KYC`)
1. **Onboarding Progression:** `GET /api/v1/onboarding/status` computes `nextStep`: `PROFILE` -> `KYC` -> `LIVENESS` -> `SALARY_CONFIG` -> `COMPLETE`.
2. **Profile Basics:** Capture `countryCode` (2-letter ISO), `phoneNumber` (`+` + digits), optional `currencyCode` and `timezone`. Auto-apply country defaults (`NG -> NGN / Africa/Lagos`, `GB -> GBP / Europe/London`, `GH -> GHS / Africa/Accra`, `KE -> KES / Africa/Nairobi`, fallback `USD / UTC`).
3. **Region-Routed Identity Verification:**
   - Nigeria (`NG`): `BVN` or `NIN` (strictly 11 digits) routed to Dojah adapter (with deterministic sandbox rules when unconfigured).
   - International: `PASSPORT` or `DRIVERS_LICENSE` (5–64 chars) routed to International adapter (`PENDING_REVIEW` or `IN_PROGRESS`).
   - **PII Protection:** Raw BVN/NIN values are never persisted in plaintext; store only masked display strings (`****6789`) and SHA-256 deduplication hashes.
   - Persist `REJECTED` verification attempts even when returning `422 KYC_VERIFICATION_REJECTED`.
4. **Biometric Liveness & Auto DVA Provisioning:** Accept base64 selfie image. On liveness pass (`APPROVED`), automatically provision a Dedicated Virtual Account (via Paystack or deterministic sandbox Wema Bank `90XXXXXXXX` fallback) and create the user's `USER_SALARY` ledger account. Manual `POST /api/v1/salary-account/provision` remains idempotent for approved users whose DVA is still pending.
5. **Salary Schedule Configuration:** Configure `employerName` (1–150 chars), `expectedSalaryMinor` (>= 100 kobo), and `expectedSalaryDay` (1–31). Compute `nextExpectedPayday` by clamping to the month's day count and rolling to next month if already passed. Always surface the explicit disclaimer that expected dates do not trigger splits until a real deposit is confirmed.

### 2.3 Destinations: Wallets & Beneficiaries (`FR-DEST`)
1. **Internal Wallets:**
   - Create/update with `name` (2–80 chars, unique active case-insensitive per user), `category` (`SAVINGS`, `EMERGENCY`, `RENT`, `BILLS`, `EDUCATION`, `TRAVEL`, `INVESTMENT`, `OTHER`), `accentColor` (`#RRGGBB`), and optional `targetAmountMinor` (`> 0`).
   - Balance is derived strictly from the wallet's `USER_WALLET` ledger account (`SUM(CREDIT) - SUM(DEBIT)`).
   - Progress bar and percentage (`0..100`) are shown only when a target is configured.
   - Archiving (`DELETE`) is blocked with `409 WALLET_NON_ZERO_BALANCE` if balance `> 0`.
2. **Move Wallet Funds Back to Salary:**
   - Requires `amountMinor > 0` and `idempotencyKey`.
   - Posts `WALLET_MOVE_TO_SALARY` (`DEBIT USER_WALLET`, `CREDIT USER_SALARY`), checks `balance >= amountMinor` under `SELECT ... FOR UPDATE`, and **does NOT** increment `salary_deposits.unallocated_amount_minor`. Returned funds remain available in `USER_SALARY` but are permanently excluded from future automatic or manual salary splits.
3. **External Bank Beneficiaries:**
   - Bank directory (`GET /api/v1/banks?country=NG`, cached 1h) and live 10-digit NUBAN resolution (`POST /api/v1/banks/resolve`, cached 1h).
   - Enforce unique active `(user_id, bank_code, account_number)`.
   - List endpoints return `maskedAccountNumber` (`****6789`) with raw `accountNumber` omitted (`null`); detail endpoint returns `accountNumber` so the UI can reveal it only on explicit user toggle.
   - Support updating `category`, `narration`, and `status` (`ACTIVE`/`PAUSED`), and soft-deleting (`DELETED`).

### 2.4 Split Rules & Priority Execution Engine (`FR-SPLIT`)
1. **Rule Configuration:**
   - Destination: `WALLET` or `BENEFICIARY` (must belong to user and not be deleted/archived; cannot create against `PAUSED` beneficiary).
   - **One Rule Per Destination:** Enforce max 1 non-deleted rule per `(user_id, destination_type, destination_id)`.
   - Allocation Type: `FIXED` (`fixedAmountMinor > 0`) XOR `PERCENTAGE` (`percentageBps` `1..10,000`, representing `0.01%..100.00%`).
   - Active Percentage Cap: Sum of `percentageBps` across all `ACTIVE` percentage rules must not exceed `10,000`.
   - Priority: Integer `1` (highest) to `10` (lowest). Tie-breaker: `created_at ASC`.
2. **Allocation Calculation & Insufficient Funds:**
   - Percentage rules calculate `floor(baseSalaryMinor * percentageBps / 10000)` against the **original confirmed salary deposit** (`salary_deposits.amount_minor`).
   - If `requestedAmountMinor > remaining`, **do NOT partial-fill**: mark rule item `SKIPPED_INSUFFICIENT_FUNDS`, keep `remaining` unchanged, and continue evaluating lower-priority rules.
   - Any unallocated remainder stays safely in `USER_SALARY`.
3. **Triggers & Dry-Run Preview:**
   - **Automatic Pay-In:** Triggered on confirmed incoming Paystack `charge.success` webhook or Admin Test Pay-In (`triggerAutoSplit: true`), using idempotency key `auto-split:deposit:{depositId}`.
   - **Manual Run Now:** `GET /api/v1/splits/run-now/preview` returns exact dry-run breakdown (`splittableAvailableMinor`, `returnedWalletFundsExcludedMinor`, `canRunNow`, `blockedReason`, per-rule outcomes). `POST /api/v1/splits/run-now` requires `Idempotency-Key` header (`manual-run:{userId}:{key}`).
4. **Three-Phase Execution Lifecycle:**
   - **Phase A (Single ACID Tx):** Check `split_executions.idempotency_key`; lock `salary_deposits` and sorted-UUID `ledger_accounts` (`FOR UPDATE`); post internal `SPLIT_ALLOCATION` immediately; post external `SPLIT_PAYOUT_HOLD` (`USER_SALARY` -> `USER_PENDING_PAYOUT`) and insert `external_transfers` (`INITIATED`); decrement `salary_deposits.unallocated_amount_minor`; commit.
   - **Phase B (Outside DB Tx):** Dispatch `INITIATED` transfers to Paystack (`split-{execId}-item-{itemId}`). Handle immediate `SUCCESS`, `FAILED`/`REVERSED`, or `PENDING`/`RETRYING`.
   - **Phase C (Webhook / Reconciliation):** Lock `external_transfers` `FOR UPDATE`; short-circuit if terminal (`SUCCESS`, `FAILED`, `REVERSED`). On settlement: post `SPLIT_PAYOUT_SETTLED` (`USER_PENDING_PAYOUT` -> `PAYOUT_CLEARING`). On failure/reversal: post `SPLIT_PAYOUT_REVERSED` (`USER_PENDING_PAYOUT` -> `USER_SALARY`), restore `salary_deposits.unallocated_amount_minor`, update execution status, and emit `TRANSFER_FAILED` notification.

### 2.5 Double-Entry Ledger Invariants (`FR-LEDGER`)
1. Every amount is `int64` minor units (`> 0`).
2. Every `ledger_transaction` has `>= 2` `ledger_entries`, identical currency, `SUM(DEBIT) == SUM(CREDIT)`, and a unique `idempotency_key` and `reference_code` (`TX-` + 10 uppercase hex).
3. User accounts (`USER_SALARY`, `USER_WALLET`, `USER_PENDING_PAYOUT`) have `allow_negative = false`; system accounts (`PROVIDER_SETTLEMENT`, `PAYOUT_CLEARING`, `PLATFORM_FEE`) have `allow_negative = true`.
4. `SPLIT_PAYOUT_SETTLED` internal clearing entries are excluded from customer/admin user-facing transaction lists so external payouts are never shown twice alongside `SPLIT_PAYOUT_HOLD`.

### 2.6 Dashboard, Transactions, Exports & Notifications (`FR-DASH`, `FR-TX`, `FR-NOTIF`)
1. **Dashboard Summary:** Return balances (`salaryBalanceMinor`, `splittableAvailableMinor`, `returnedWalletFundsExcludedMinor`, `totalWalletBalanceMinor`, `pendingPayoutMinor`), `fundStatus` (`AVAILABLE` vs `UNAVAILABLE`), `salaryExpectedButNotReceived` flag, month-over-month change %, `monthlyCashFlow[]` (3–12 months: wallet vs beneficiary outflows), `topWallets` (max 5), `recentTransactions` (max 6), unread count, and recent notifications (max 5).
2. **Transactions & Exports:** SQL-filtered & paginated transactions (`scope`, `status`, `search`, `from`, `to`, `page`, `size`), aggregate `totalInflowMinor`/`totalOutflowMinor`/`netMinor`, single transaction receipt with ledger entries, downloadable PDF receipt, downloadable PDF statement, and RFC-4180 UTF-8 CSV statement with spreadsheet formula neutralization (`=`, `+`, `-`, `@`, `\t`, `\r` prefixed with `'`, preserving negative numeric values).
3. **Notifications & Background Jobs:** In-app notification bell with read/read-all, 6 preference toggles (`emailSalaryReceived`, `emailSplitCompleted`, `emailTransferFailed`, `emailPaydayReminder`, `emailMonthlySummary`, `inAppEnabled`), transactional emails via Brevo (with Resend fallback and dev stdout fallback), and PostgreSQL advisory-lock scheduled jobs (`reconcile_pending_transfers` every 5m, `recover_stuck_splits` every 10m, `upcoming_salary_reminders` daily 08:00 UTC checking preferences, `monthly_split_summaries` 1st of month 09:00 UTC checking preferences).
4. **GDPR / User Data Export:** `GET /api/v1/profile/export` downloads `paysplit-user-data.json` containing profile, masked salary account, wallets, beneficiaries, split rules, split history (up to 50), notifications (up to 50), and notification preferences.

### 2.7 Admin Operations (`FR-ADMIN`)
1. **Overview:** Platform KPIs (`totalUsers`, `verifiedUsers`, `pendingVerificationUsers`, `suspendedUsers`, `totalSalaryPaidMinor`, `totalVolumeProcessedMinor`, `pendingTransfersCount`, `failedTransfersCount`, `failedWebhooksCount`), 7 recent users, 7 recent salary payments.
2. **User Management & Compliance:** Paginated/filtered directory (`search`, `kycStatus`, `accountStatus`), full user detail view, suspend/reactivate (suspending revokes all refresh tokens + audit logs), manual KYC approve/reject (approve auto-provisions DVA; reject requires >= 5 char reason).
3. **Test Salary Pay-In Simulator:** Idempotent `POST /api/v1/admin/pay-ins` (requires `Idempotency-Key`, amount `100..50000000000` kobo). Commits deposit + Phase A split reservation first, then runs Phase B external dispatch outside any DB transaction.
4. **Global Ledger, Audit Log & System Status:** Paginated SQL-filtered global transactions, immutable audit log search, and system integration readiness + recent webhook events.

---

## 3. Non-Functional Requirements

### 3.1 Security & Error Contract
- **Error Format:** RFC 9457 `ProblemDetail` (`application/problem+json`) with `type`, `title`, `status`, `detail`, `code`, optional `fieldErrors`, `timestamp`, and `traceId`.
- **Rate Limiting:** Per-IP/email/user rate limiting on registration, verification, resend OTP, login, forgot/reset password, and `run-now` returning `429 RATE_LIMITED`.
- **Security Headers (Next.js):** `X-Content-Type-Options: nosniff`, `Referrer-Policy: strict-origin-when-cross-origin`, `X-Frame-Options: DENY`, `poweredByHeader: false`.
- **Secrets:** Zero secrets in `NEXT_PUBLIC_*`, zero committed `.env` files, `.env.example` placeholders only.

### 3.2 Visual Fidelity & Accessibility (WCAG 2.2 AA)
- Strict adherence to Figma file `lvhOGOmnrBQYJDRNdbIP9D` tokens, typography (`Inter` + `.tabular-money`), double-nested `SurfaceFrame` cards, dark hero glows, gradients, and layout geometry.
- Contrast overrides: `#1F6493` (`Blue 700`) for primary white-text CTA buttons and links (`6.36:1`), `#15803D`/`#C81E1E`/`#B45309` on soft status pill backgrounds.
- Semantic landmarks (`<header>`, `<nav>`, `<main>`, `<aside>`), skip-to-content link, `focus-visible` outlines, keyboard-accessible dialogs/tabs/OTP inputs, `aria-live` status updates, and `ResponsiveDataView` card lists on mobile (`390px`) with zero horizontal overflow.

### 3.3 Mandatory 5 UI States + 12 PRD States Checklist
Every screen must handle **`default`**, **`empty`**, **`loading`** (skeletons), **`error`** (actionable retry + RFC 9457 parsing), and **`success`** states, plus all 12 PRD domain states:
1. No Wallets
2. No Beneficiaries
3. No Split Rules
4. No Salary Received
5. Salary Account Provisioning Pending
6. Salary Expected But Not Received
7. No Transactions
8. KYC Action Required
9. Provider Temporarily Unavailable / Backend Wake-Up
10. Split Pending / Partially Completed / Failed
11. Transfer Pending / Failed / Retrying / Reversed
12. No Admin Test Runs


---

## 4. PRD v1.2 & Scope Alignment Notes

Aligned with the 30-page **PaySplit PRD v1.2**, 9-page **Assessment Project Scope v0.1**, and 4-page **Full Stack Engineer Brief**:

1. **Pre-KYC Permitted Draft Actions (`FR-06`, `FR-16`, `FR-17`):**
   - Verified-email users whose KYC is not yet `APPROVED` may access the dashboard, view/edit profile & settings, view verification status, create/edit Wallets, add/edit Beneficiaries, and create/edit **Draft** (`DRAFT`) split rules.
   - Activating split rules (`ACTIVE`), executing splits (`AUTOMATIC_PAYIN` / `MANUAL_RUN_NOW`), provisioning/funding DVA transfers, initiating external Beneficiary payouts, and moving Wallet funds back to the salary account remain strictly blocked by backend eligibility guards until KYC is `APPROVED` and the salary account is `ACTIVE`.
2. **Wallet Creation Flows & Fields (`FR-09`):**
   - Includes optional `description` alongside `name`, `category`, `accentColor`, and optional `targetAmountMinor`.
   - Supports two explicit submission outcomes: **Save Wallet** and **Save Wallet and Create Split Rule** (preselecting the newly created Wallet).
3. **Beneficiary Creation Flows & Categories (`FR-12`):**
   - Includes recipient `name` / alias (required; populated/confirmed via account-name lookup where supported), `category` (`Family`, `Personal`, `Rent`, `Utilities`, `Education`, `Bills`, `Other`), `bankCode`, `accountNumber`, and optional `narration`.
   - Supports two explicit submission outcomes: **Save Beneficiary** and **Save Beneficiary and Create Split Rule** (preselecting the newly created Beneficiary).
4. **Destination Detail Reconfiguration & Review-Before-Activate (`FR-10`, `FR-13`, `FR-16`):**
   - Wallet and Beneficiary detail screens allow creating a split rule if none exists, or reconfiguring the existing linked rule directly from the detail view.
   - Split-rule creation includes a clear summary review (rule name, destination, allocation method & value, priority) before explicit activation, while saving as `DRAFT` never initiates financial movement.
5. **Submission & Contract Deliverables (`Project Scope §9 & §12`, `Full Stack Brief §3`):**
   - Maintain `docs/TOOL_CHOICES.md` justifying languages, frameworks, sandboxes, hosting platforms, and tools, alongside an OpenAPI 3.1 contract (`docs/openapi.yaml` + `docs/API_CONTRACT.md`) as the single source of truth between Go and Next.js.
