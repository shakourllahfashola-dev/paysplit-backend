# PaySplit REST API Contract (`v1`)

- **Base URL:** `/api/v1`
- **Machine-Readable OpenAPI 3.1 Spec:** [`docs/openapi.yaml`](./openapi.yaml) (served live at `GET /openapi.yaml`)
- **Content-Type:** `application/json` (except binary PDF/CSV downloads)
- **Authentication:** `Authorization: Bearer <accessToken>` (HS256 JWT, 15m TTL)
- **Error Format:** RFC 9457 `application/problem+json`:
  ```json
  {
    "type": "about:blank",
    "title": "Bad Request",
    "status": 400,
    "detail": "Validation failed",
    "code": "VALIDATION_ERROR",
    "fieldErrors": { "email": "Enter a valid email address." },
    "timestamp": "2026-12-13T12:00:00Z",
    "traceId": "uuid"
  }
  ```

## 1. System Health
- `GET /api/v1/system/health` *(Public)* — `200 { status, service, version, database, timestamp }` or `503 DATABASE_UNAVAILABLE`.
- `GET /healthz`, `GET /readyz` *(Public)* — liveness and DB readiness probes.

## 2. Customer Auth (`/api/v1/auth`)
| Method & Path | Auth | Payload / Params | Responses |
| :--- | :--- | :--- | :--- |
| `POST /register` | Public | `{ firstName, lastName, email, password, confirmPassword }` | `201 { userId, email, emailVerified, message }`, `400`, `409 EMAIL_ALREADY_EXISTS`, `429` |
| `POST /verify-email` | Public | `{ email, code (6 digits) }` | `200 AuthSessionResponse`, `400 INVALID_VERIFICATION_CODE / VERIFICATION_CODE_EXPIRED` |
| `POST /resend-verification` | Public | `{ email }` | `200 { message }` (anti-enumeration) |
| `POST /login` | Public | `{ email, password, rememberMe? }` | `200 AuthSessionResponse`, `401 INVALID_CREDENTIALS`, `403 EMAIL_NOT_VERIFIED` |
| `POST /refresh` | Public | `{ refreshToken }` | `200 AuthSessionResponse`, `401 INVALID_REFRESH_TOKEN` (revokes token family on reuse) |
| `POST /logout` | Public | `{ refreshToken? }` | `200 { message }` |
| `POST /forgot-password` | Public | `{ email }` | `200 { message }` (anti-enumeration) |
| `POST /reset-password` | Public | `{ email, code, newPassword, confirmPassword }` | `200 { message }`, `400` |
| `GET /me` | `CUSTOMER` | — | `200 UserProfileView` |

## 3. Profile, Onboarding, KYC & Salary Account
| Method & Path | Auth / Guard | Payload | Responses |
| :--- | :--- | :--- | :--- |
| `GET /profile` | Auth | — | `200 Profile + SalaryAccount` |
| `PATCH /profile` | Auth | `{ firstName, lastName, phoneNumber?, timezone }` | `200 Profile`, `400 INVALID_TIMEZONE` |
| `POST /profile/change-password` | Auth | `{ currentPassword, newPassword }` | `200 { message }`, `400 INVALID_CURRENT_PASSWORD` |
| `GET /profile/export` | Auth | — | `200 application/json` attachment |
| `GET /onboarding/status` | Auth | — | `200 OnboardingStatusResponse` |
| `PUT /onboarding/profile` | Auth | `{ countryCode, phoneNumber, currencyCode?, timezone? }` | `200 OnboardingStatusResponse` |
| `GET /kyc/status` | Auth | — | `200 KYCSummaryView` |
| `POST /kyc/verify-identity` | Auth | `{ regionCode, idType (BVN|NIN|PASSPORT|DRIVERS_LICENSE), idValue }` | `200 KYCSummaryView`, `422 KYC_VERIFICATION_REJECTED` |
| `POST /kyc/liveness` | Auth | `{ selfieBase64 }` | `200 { kyc, salaryAccount? }`, `422 KYC_LIVENESS_FAILED` |
| `GET /salary-account` | Auth | — | `200 { provisioned, kycStatus, account? }` |
| `POST /salary-account/provision` | `KYC_APPROVED` | — | `200 SalaryAccountSummary` |
| `PUT /salary-account/schedule` | `KYC_APPROVED` + `ACTIVE_SALARY` | `{ employerName, expectedSalaryMinor (>=100), expectedSalaryDay (1..31) }` | `200 SalaryAccountViewResponse` |

## 4. Banks, Wallets & Beneficiaries
| Method & Path | Auth / Guard | Payload / Params | Responses |
| :--- | :--- | :--- | :--- |
| `GET /banks` | Auth | `?country=NG` | `200 BankInfo[]` |
| `POST /banks/resolve` | Auth | `{ bankCode, accountNumber (10 digits) }` | `200 ResolvedBankAccount`, `422 BANK_ACCOUNT_RESOLUTION_FAILED` |
| `GET /wallets` | Auth | — | `200 WalletSummaryView[]` |
| `POST /wallets` | Auth | `{ name, category, description?, accentColor?, targetAmountMinor? }` | `201 WalletSummaryView`, `409 WALLET_NAME_EXISTS` |
| `GET /wallets/activity` | Auth | `?direction=&search=&page=0&size=10` | `200 WalletActivityPageResponse` |
| `GET /wallets/{walletId}` | Auth | — | `200 WalletDetailView` |
| `PATCH /wallets/{walletId}` | Auth | `{ name, category, description?, accentColor?, targetAmountMinor? }` | `200 WalletDetailView` |
| `DELETE /wallets/{walletId}` | Auth | — | `204`, `409 WALLET_NON_ZERO_BALANCE` |
| `GET /wallets/{walletId}/activity` | Auth | `?direction=&search=&page=0&size=10` | `200 WalletActivityPageResponse` |
| `POST /wallets/{walletId}/move-to-salary` | `KYC_APPROVED` + `ACTIVE_SALARY` | `{ amountMinor, idempotencyKey, description? }` | `200 MoveToSalaryResponse`, `422 INSUFFICIENT_BALANCE` |
| `GET /beneficiaries` | Auth | — | `200 BeneficiaryView[]` (`accountNumber: null`, `maskedAccountNumber` set) |
| `POST /beneficiaries` | Auth | `{ name?, bankCode, accountNumber, category, narration? }` | `201 BeneficiaryView`, `409 BENEFICIARY_EXISTS` |
| `GET /beneficiaries/{beneficiaryId}` | Auth | — | `200 BeneficiaryView` |
| `PATCH /beneficiaries/{beneficiaryId}` | Auth | `{ name?, category?, narration?, status? (ACTIVE|PAUSED) }` | `200 BeneficiaryView` |
| `DELETE /beneficiaries/{beneficiaryId}` | Auth | — | `204` |
| `GET /beneficiaries/{beneficiaryId}/transfers` | Auth | `?page=0&size=10` | `200 Paginated ExternalTransfer[]` |

## 5. Split Rules & Executions
| Method & Path | Auth / Guard | Payload / Params | Responses |
| :--- | :--- | :--- | :--- |
| `GET /split-rules` | Auth | `?status=(ALL|DRAFT|ACTIVE|PAUSED)&search=` | `200 SplitRulesOverviewResponse` |
| `POST /split-rules` | Auth | `{ name, destinationType, destinationId, allocationType, fixedAmountMinor?, percentageBps?, priority (1..10), status? }` | `201 SplitRuleView`, `403`, `409 RULE_ALREADY_EXISTS_FOR_DESTINATION`, `422 PERCENTAGE_TOTAL_EXCEEDED` |
| `PATCH /split-rules/{ruleId}` | Auth | `{ name, allocationType, fixedAmountMinor?, percentageBps?, priority, status? }` | `200 SplitRuleView` |
| `PATCH /split-rules/{ruleId}/status` | Auth | `{ status (DRAFT|ACTIVE|PAUSED) }` | `200 SplitRuleView` |
| `DELETE /split-rules/{ruleId}` | Auth | — | `204` |
| `GET /splits/run-now/preview` | `KYC_APPROVED` + `ACTIVE_SALARY` | — | `200 RunNowPreviewResponse` |
| `POST /splits/run-now` | `KYC_APPROVED` + `ACTIVE_SALARY` | Header `Idempotency-Key`, `{ salaryDepositId? }` | `200 SplitExecutionDetailResponse`, `400 IDEMPOTENCY_KEY_REQUIRED`, `422` |
| `GET /splits/history` | `KYC_APPROVED` + `ACTIVE_SALARY` | `?status=&page=0&size=10` | `200 SplitHistoryPageResponse` |
| `GET /splits/history/{executionId}` | `KYC_APPROVED` + `ACTIVE_SALARY` | — | `200 SplitExecutionDetailResponse` |

## 6. Dashboard, Transactions, Notifications & Webhooks
- `GET /dashboard/summary?months=6` *(Auth)* -> `200 DashboardSummaryResponse`
- `GET /transactions?scope=&status=&search=&from=&to=&page=0&size=10` *(Auth)* -> `200 TransactionPageResponse`
- `GET /transactions/{transactionId}` *(Auth)* -> `200 TransactionReceiptResponse`
- `GET /transactions/{transactionId}/receipt.pdf` *(Auth)* -> `200 application/pdf`
- `GET /transactions/statement.csv?from=&to=&scope=` *(Auth)* -> `200 text/csv`
- `GET /transactions/statement.pdf?from=&to=&scope=` *(Auth)* -> `200 application/pdf`
- `GET /notifications?limit=20`, `POST /notifications/{id}/read`, `POST /notifications/read-all`, `GET/PATCH /notifications/preferences` *(Auth)*
- `POST /webhooks/paystack` *(HMAC-SHA512 `x-paystack-signature`)*, `POST /webhooks/dojah` *(HMAC-SHA256 `x-dojah-signature`)*

## 7. Isolated Admin Portal (`/api/v1/admin`)
- Public Auth: `POST /admin/auth/{login,refresh,logout,forgot-password,reset-password}` (`role == ADMIN`)
- Protected (`ROLE_ADMIN`):
  - `GET /admin/me`, `GET /admin/overview`
  - `GET /admin/users?search=&kycStatus=&accountStatus=&page=0&size=10`
  - `GET /admin/users/{userId}`
  - `PATCH /admin/users/{userId}/status` (`{ active, reason? }`)
  - `POST /admin/users/{userId}/kyc-review` (`{ decision: APPROVE|REJECT, reason? }`)
  - `GET /admin/pay-ins?page=0&size=10`, `POST /admin/pay-ins` (`Idempotency-Key` + `{ userId, amountMinor, senderName?, triggerAutoSplit?, notes? }`)
  - `GET /admin/transactions?type=&status=&search=&page=0&size=15`
  - `GET /admin/audit-logs?search=&page=0&size=15`
  - `GET /admin/system-status`
  - `PATCH /admin/settings/profile`, `POST /admin/settings/change-password`
