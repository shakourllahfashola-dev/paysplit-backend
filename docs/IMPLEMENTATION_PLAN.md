# PaySplit Implementation Plan (Go + Next.js)

This plan maps every functional and non-functional requirement into an idiomatic **Go** backend (`paysplit-backend`) and **Next.js + TypeScript** frontend (`paysplit-frontend`) built strictly in sequential phases.

---

## 1. Go Backend Architecture Blueprint (`paysplit-backend`)

### 1.1 Idiomatic Package Structure
```text
paysplit-backend/
├── cmd/api/main.go                 # Wire dependencies, HTTP server, scheduler, graceful shutdown
├── internal/
│   ├── config/                     # Env loading & validation
│   ├── platform/
│   │   ├── db/                     # pgxpool setup, tx manager, sorted-UUID locking helpers
│   │   ├── problem/                # RFC 9457 ProblemDetail responses & domain error mapping
│   │   ├── security/               # HS256 JWT, BCrypt (cost 12), OTP/token hashing, PII masking, HMAC
│   │   ├── ratelimit/              # In-memory token bucket rate limiter + cleanup
│   │   ├── cache/                  # Bounded TTL cache (bank list, NUBAN resolution)
│   │   └── scheduler/              # PostgreSQL advisory-locked cron jobs
│   ├── domain/                     # Pure Go models, enums, minor-unit Money & bps math, port interfaces
│   ├── repository/postgres/        # Parameterized SQL queries & pgx row mapping
│   ├── service/                    # Business rules, 3-phase split engine, ledger, auth, onboarding, admin
│   ├── provider/                   # Hexagonal adapters: paystack, dojah, international, brevo, resend, noop
│   └── handler/                    # chi HTTP routers, middleware, request validation, PDF/CSV exports
├── migrations/                     # Sequential SQL migrations (000001..00000N.up.sql / .down.sql)
├── docs/
│   ├── ARCHITECTURE.md
│   ├── API_CONTRACT.md             # Formal OpenAPI-aligned contract written prior to frontend integration
│   └── openapi.yaml                # OpenAPI 3.1 spec consumed by frontend typegen
├── docker-compose.yml              # Local PostgreSQL 16 (port 5435)
├── Dockerfile                      # Multi-stage static Go binary build
└── .env.example                    # Placeholder environment configuration
```

### 1.2 Library Selection
- **HTTP Router:** `github.com/go-chi/chi/v5` (idiomatic `net/http` middleware composition, clean sub-routers for `/api/v1` and `/api/v1/admin`).
- **Database:** `github.com/jackc/pgx/v5` (`pgxpool`) + `github.com/golang-migrate/migrate/v4` (embedded SQL migrations).
- **Auth & Security:** `github.com/golang-jwt/jwt/v5`, `golang.org/x/crypto/bcrypt`, `crypto/hmac`, `crypto/sha256`, `crypto/sha512`, `crypto/subtle`.
- **Validation & Logging:** `github.com/go-playground/validator/v10`, standard library `log/slog`.
- **Rate Limiting & Exports:** `golang.org/x/time/rate`, `github.com/go-pdf/fpdf` (pure Go PDF receipts/statements), standard library `encoding/csv` (with formula neutralization).
- **Testing:** `testing`, `net/http/httptest`, `github.com/stretchr/testify`, PostgreSQL integration test suite against local Docker PostgreSQL 16 + `httptest.Server` mock providers.

---

## 2. Next.js Frontend Architecture Blueprint (`paysplit-frontend`)

### 2.1 Application Structure
```text
paysplit-frontend/
├── public/images/                  # Visual assets exported cleanly from Figma (lvhOGOmnrBQYJDRNdbIP9D)
├── src/
│   ├── app/
│   │   ├── globals.css             # Tailwind CSS v4 @theme tokens matching Figma exactly
│   │   ├── layout.tsx              # Inter font, skip link, Query & Toast providers
│   │   ├── api/                    # Same-origin BFF Route Handlers (/api/auth/*, /api/admin/auth/*, /api/proxy/[...path])
│   │   ├── (marketing)/            # /, /terms, /privacy
│   │   ├── (auth)/                 # /login, /register, /verify-email, /forgot-password, /reset-password
│   │   ├── (onboarding)/           # /onboarding/profile, /onboarding/kyc, /onboarding/liveness
│   │   ├── (dashboard)/            # /dashboard, /wallets*, /beneficiaries*, /split-rules, /split-history, /transactions, /settings
│   │   └── (admin)/                # /admin/login, /admin/forgot-password, /admin/reset-password, /admin, /admin/users*, /admin/transactions, /admin/pay-in, /admin/settings
│   ├── proxy.ts                    # Server route guard isolating Customer & Admin HttpOnly cookie sessions
│   ├── server/bff/                 # Cookie management, upstream fetch with timeout/wake-up retry, auth route helpers
│   ├── ui/                         # Design-system primitives, layout shells (TopNav, MobileBottomNav, KycWizardShell, AdminShell), shared state primitives
│   ├── modules/                    # Domain feature hooks, Zod schemas, modals, and charts (auth, onboarding, dashboard, destinations, splits, transactions, settings, admin)
│   └── lib/                        # apiClient, problem-detail parser, money/bps formatters, OpenAPI generated types
├── e2e/                            # Playwright E2E + @axe-core/playwright WCAG 2.2 AA audits
├── vitest.config.ts
├── playwright.config.ts
├── next.config.ts
└── .env.example
```

---

## 3. Requirement-to-Workstream Mapping

| Requirement Area | Go Backend Workstream | Database Tables | Frontend Workstream | Verification |
| :--- | :--- | :--- | :--- | :--- |
| **Health & Infra** | `config`, `platform/db`, `platform/problem`, `handler/system` | `audit_logs`, `idempotency_records` | `api/proxy`, `lib/api`, `ErrorBanner` | `GET /api/v1/system/health`, BFF cold-start/error unit tests |
| **Auth & Portal RBAC** | `service/auth`, `platform/security`, `handler/auth` | `users`, `email_verification_tokens`, `password_reset_tokens`, `refresh_tokens` | `(auth)/*`, `(admin)/admin/login*`, `api/auth/*`, `api/admin/auth/*`, `proxy.ts` | BCrypt, OTP, token reuse revocation tests, E2E auth + isolation audit |
| **Onboarding, KYC & DVA** | `service/kyc`, `service/salaryaccount`, `provider/{dojah,international,paystack}` | `kyc_verifications`, `salary_accounts`, `ledger_accounts` | `(onboarding)/*`, `SalarySetupModal`, `IdentityApprovedModal` | Masked PII + hash tests, auto-DVA tests, E2E KYC flow |
| **Wallets & Beneficiaries** | `service/wallet`, `service/beneficiary`, `service/ledger`, `provider/paystack` | `wallets`, `beneficiaries`, `ledger_transactions`, `ledger_entries` | `/wallets*`, `/beneficiaries*`, `MoveToSalaryModal`, `BeneficiaryFormModal` | Balance derivation, `move-to-salary` exclusion, NUBAN resolve & masking tests |
| **Split Rules & Engine** | `service/splitrule`, `service/splitexec`, `service/settlement`, `scheduler` | `split_rules`, `salary_deposits`, `split_executions`, `split_execution_items`, `external_transfers`, `webhook_events` | `/split-rules`, `/split-history`, `SplitRuleFormModal`, `RunNowModal`, `SplitExecutionDetailModal` | Deterministic floor math, skip insufficient funds, 3-phase concurrency & webhook idempotency tests |
| **Dashboard, Tx & Exports** | `service/dashboard`, `service/transaction`, `service/notification`, `handler/export` | `notifications`, `notification_preferences` | `/dashboard`, `/transactions`, `/settings`, `CashFlowChart`, `SalaryPartitionDonut`, `TransactionReceiptModal` | SQL filter/pagination, CSV formula neutralization, PDF generation, E2E + axe-core |
| **Admin Operations** | `service/admin`, `handler/admin` | `admin_test_payins`, `audit_logs` | `/admin`, `/admin/users*`, `/admin/transactions`, `/admin/pay-in`, `/admin/settings` | RBAC enforcement, KYC decision, Test Pay-In phase separation, E2E admin suite |

---

## 4. Phased Delivery Roadmap

- **Phase 0:** Product discovery, Figma design audit, requirements analysis, and implementation plan.
- **Phase 1:** Go backend + Next.js frontend project foundations, PostgreSQL Docker setup, `.env.example`, `chi` router, `pgxpool`, RFC 9457 error handler, structured `slog` logging, health endpoint, initial migration & tests, initial `docs/ARCHITECTURE.md`.
- **Phase 2:** Complete PostgreSQL migrations (`000001`–`000007`), domain models, repositories, services, hexagonal provider adapters, background scheduler, and unit/integration tests grouped by domain (`Auth`, `KYC/SalaryAccount`, `Ledger/Wallets/Beneficiaries`, `Split Engine/Webhooks`, `Dashboard/Transactions/Exports/Notifications`, `Admin`).
- **Phase 3:** API completion, OpenAPI 3.1 spec + `docs/API_CONTRACT.md`, comprehensive integration/DB/RBAC/webhook/concurrency verification and backend test report.
- **Phase 4:** Next.js Tailwind v4 `@theme` setup, Figma asset export, UI primitives, layout shells, and all marketing/auth/onboarding/customer/admin screens with all 5 UI + 12 PRD states and visual verification checklist (`1440px` & `390px`).
- **Phase 5:** OpenAPI type generation, BFF cookie proxy integration, TanStack Query wiring, end-to-end journey verification with real Go backend, removal of any temporary mocks.
- **Phase 6:** Full-stack E2E (`Playwright`), WCAG 2.2 AA (`@axe-core/playwright`), security review, responsive/performance/data integrity verification, defect fixes.
- **Phase 7:** Final startup & build verification, comprehensive `README.md` in both repos, clean Git history, and final delivery report.
