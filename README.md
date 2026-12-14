# PaySplit Backend (`shakourllahfashola-dev/paysplit-backend`)

Production-grade **Go 1.25.1 (`net/http`, `chi/v5`, `pgx/v5`) + PostgreSQL** REST API powering **PaySplit** — a personal-finance fintech platform that automatically splits incoming salary deposits across internal savings wallets and external bank beneficiaries according to user-defined priority rules, backed by an immutable double-entry ledger.

This repository owns the double-entry accounting ledger, three-phase priority split engine, Paystack virtual accounts & bank transfers, Dojah Nigeria KYC + liveness verification (with international document fallback), pure-Go `fpdf` receipts & formula-safe CSV statements, Brevo transactional emails (with Resend fallback), PostgreSQL advisory-locked background reconciliation, and RBAC-isolated Admin operations endpoints. It integrates directly with [`shakourllahfashola-dev/paysplit-frontend`](https://github.com/shakourllahfashola-dev/paysplit-frontend).

---

## Submission Deliverables & Live Links

| Deliverable Criterion | Resource / Link |
| :--- | :--- |
| **Live Web App (Free Host — Vercel)** | [https://app-paysplit.vercel.app](https://app-paysplit.vercel.app) |
| **Live Admin Console (Free Host — Vercel)** | [https://app-paysplit.vercel.app/admin/login](https://app-paysplit.vercel.app/admin/login) |
| **Live Backend API (Free Host — Koyeb)** | [https://app-paysplit-api.cloud.mistral.run](https://app-paysplit-api.cloud.mistral.run) ([Health Check](https://app-paysplit-api.cloud.mistral.run/api/v1/system/health)) |
| **Live OpenAPI 3.1 Specification** | [https://app-paysplit-api.cloud.mistral.run/openapi.yaml](https://app-paysplit-api.cloud.mistral.run/openapi.yaml) |
| **Product Demo Video (4m 51s, 1080p)** | [Watch Walkthrough on Google Drive](https://drive.google.com/file/d/12-0r16XvsKaj0m5oVlmeMfrR2RqZvpxo/view?usp=sharing) |
| **Public Backend Repository** | [`https://github.com/shakourllahfashola-dev/paysplit-backend`](https://github.com/shakourllahfashola-dev/paysplit-backend) |
| **Public Frontend Repository** | [`https://github.com/shakourllahfashola-dev/paysplit-frontend`](https://github.com/shakourllahfashola-dev/paysplit-frontend) |
| **Overview of Approach** | [Overview of Approach & Architecture](#overview-of-approach--architecture) & [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) |
| **API Contract & Requirements** | [`docs/API_CONTRACT.md`](docs/API_CONTRACT.md) & [`docs/REQUIREMENTS_ANALYSIS.md`](docs/REQUIREMENTS_ANALYSIS.md) |
| **Setup & How to Run** | [Local Setup & How to Run](#local-setup--how-to-run) |
| **Tool-Choice Writeup (Required)** | [Tool-Choice Writeup](#tool-choice-writeup-languages-frameworks-sandboxes-platforms--tools) & [`docs/TOOL_CHOICES.md`](docs/TOOL_CHOICES.md) |

### Live Reviewer Demo Credentials (Sandbox)

- **Admin Console URL:** [https://app-paysplit.vercel.app/admin/login](https://app-paysplit.vercel.app/admin/login)
- **Admin Email:** `admin@paysplit.ng`
- **Admin Password:** `PsAdmin!7fdb09592754fab19A` _(shared live reviewer account — please do not change this password; local development `.env.example` defaults to `AdminPaySplit123!` when `SEED_ADMIN_ENABLED=true`)_
- **Customer Onboarding KYC (Dojah Sandbox):** Nigeria `BVN: 22222222222` or `NIN: 70123456789` (also available via one-click autofill buttons on `/onboarding/kyc`).

> **Note on Free-Tier Cold Starts:** This service runs as a statically linked Go binary inside a `gcr.io/distroless/static-debian12:nonroot` container on Koyeb's free tier (`512 MB` RAM), which sleeps after idle intervals. Because there is no JVM warm-up, cold wake-up completes within seconds, and `/api/v1/system/health`, `/healthz`, `/readyz`, and the Next.js BFF proxy handle wake-up gracefully.

---

## Overview of Approach & Architecture

PaySplit's backend is built as an idiomatic Go **Modular Monolith with Hexagonal (Ports & Adapters) boundaries** ([`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md)). Every money movement commits atomically inside PostgreSQL while all external vendors remain strictly isolated behind Go domain interfaces (`PaymentGateway`, `KYCVerifier`, `EmailSender`).

```text
┌───────────────────────┐  ┌───────────────────────┐
│  Next.js 16 BFF Proxy │  │    Signed Webhooks    │
│   Bearer JWT + Idem.  │  │ Paystack HMAC • Dojah │
└───────────┬───────────┘  └───────────┬───────────┘
            │                          │
            └────────────┬─────────────┘
                         ▼
┌──────────────────────────────────────────────────┐
│    Go 1.25 Modular Monolith (chi/v5, Koyeb)      │
│    Auth • KYC • Split Engine • Ledger • Admin    │
└───────────┬──────────────────────────┬───────────┘
            │                          │
  SELECT FOR UPDATE              Hexagonal Ports
 Double-Entry Ledger         Payment • KYC • Email
            │                          │
            ▼                          ▼
┌───────────────────────┐  ┌───────────────────────┐
│   PostgreSQL (pgx/v5) │  │  External Sandboxes   │
│  Supabase Pool :5432  │  │ Paystack•Dojah•Brevo  │
└───────────────────────┘  └───────────────────────┘
```

### 1. Double-Entry Ledger, Integer Minor-Unit Precision & Deadlock-Free Locking

- **Zero Floating-Point Arithmetic:** All monetary values are stored and calculated in exact 64-bit integer minor units (`int64` `kobo` for `NGN`, where `₦1.00 = 100 kobo`). Percentage split rules use `int32` basis points (`1–10,000 bps`, where `10,000 bps = 100.00%`) computed via overflow-safe `math/big` floor division ([`internal/domain/money/money.go`](internal/domain/money/money.go)) against the original confirmed salary deposit amount so rounding can never exceed available funds.
- **Immutable Balanced Postings:** Every financial mutation commits a balanced `ledger_transactions` + `ledger_entries` group (`>= 2` entries, matching currency, `SUM(DEBIT) == SUM(CREDIT)`, unique idempotency key & `TX-...` reference code).
- **Deadlock-Free Locking & Returned-Funds Exclusion:** Multi-account transfers acquire locks in ascending UUID order via `SortUUIDs` ([`internal/platform/db/db.go`](internal/platform/db/db.go)) before issuing `SELECT ... FOR UPDATE`. Funds recalled from an internal Wallet back to Available Salary via **Move to Salary** stay immediately spendable and are excluded from future automatic or manual `Run Now` re-splitting.

### 2. Three-Phase Priority Split Engine & External Payout Safety

When a salary deposit arrives (via HMAC-SHA512 verified Paystack webhook or Admin Test Pay-In) or a user triggers **Run Now**, active `SPLIT_RULES` execute in user-defined priority order (`1` highest -> `10` lowest), skipping lower-priority rules that exceed remaining balance with explicit reason codes and leaving any unallocated remainder in `USER_SALARY_AVAILABLE`:

1. **Phase A — ACID Lock & Reservation:** Acquires `SELECT ... FOR UPDATE` on the salary deposit and sorted ledger accounts, posts internal `WALLET` transfers atomically, reserves external `BENEFICIARY` payouts into `PENDING_PAYOUT`, records idempotency state, and commits — releasing database connections rapidly.
2. **Phase B — Lock-Free External Dispatch:** Dispatches external Paystack bank transfers outside database transaction locks using idempotent provider references.
3. **Phase C — Webhook Settlement & Advisory-Locked Reconciliation:** Signed Paystack webhooks (`HMAC-SHA512`) and PostgreSQL advisory-locked (`pg_try_advisory_xact_lock`) background jobs (`reconcile_pending_transfers`, `recover_stuck_splits`, `upcoming_salary_reminders`, `monthly_split_summaries`) finalize settled payouts (`COMPLETED`) or reverse held funds (`FAILED`/`REVERSED`) safely across restarts or multiple instances.

### 3. Security, Privacy & Operational Isolation

- **Stateless HS256 JWT + Portal RBAC:** [`internal/handler/routes.go`](internal/handler/routes.go) enforces `RoleCustomer` on `/api/v1/**` customer routes and `RoleAdmin` on `/api/v1/admin/**`, paired with BCrypt (cost `12`) password hashing, single-use SHA-256 OTPs, refresh-token rotation with reuse-family revocation, and per-key token-bucket rate limiting (`golang.org/x/time/rate`).
- **PII Protection & Auditability:** Raw BVN/NIN values are never persisted in plaintext — only masked display strings and salted SHA-256 deduplication hashes are stored, alongside immutable `audit_logs` for administrative actions.
- **Standardized Error Contracts:** All domain, validation, auth, and rate-limit failures serialize as RFC 9457 `application/problem+json` with `traceId` correlation and `fieldErrors`.

### 4. Repository & Package Architecture

```text
paysplit-backend/
├── cmd/api/main.go                 # Config loading, pgxpool, migrations, scheduler, HTTP server & SIGTERM shutdown
├── internal/
│   ├── config/                     # Typed env loading & startup validation
│   ├── domain/                     # Models, enums, port interfaces, overflow-safe kobo & bps math (domain/money)
│   ├── platform/
│   │   ├── cache/                  # Bounded TTL cache (banks, NUBAN resolution)
│   │   ├── db/                     # pgxpool, embedded SQL migrator, TxManager, sorted-UUID locking (SortUUIDs)
│   │   ├── export/                 # Pure-Go go-pdf/fpdf receipts/statements + formula-safe CSV builder
│   │   ├── httpserver/             # chi/v5 router, OpenAPI endpoint, /healthz, /readyz, /api/v1/system/health
│   │   ├── problem/                # RFC 9457 ProblemDetail error mapper & writer
│   │   ├── ratelimit/              # IP/keyed token-bucket limiters (golang.org/x/time/rate)
│   │   ├── scheduler/              # PostgreSQL pg_try_advisory_xact_lock background runner
│   │   └── security/               # HS256 JWT manager, BCrypt, OTP/token hashing, HMAC, PII masking
│   ├── provider/                   # Paystack, Dojah/International KYC, Brevo/Resend email adapters
│   ├── repository/postgres/        # Parameterized SQL repositories (auth, kyc, ledger, destinations, splits, admin)
│   ├── service/                    # Business rules, SplitEngine, WebhookService, NotificationService, AdminService
│   ├── handler/                    # chi/v5 HTTP handlers & RBAC/KYC/salary-account middleware
│   └── app/                        # Application bootstrap & live PostgreSQL integration suites
├── migrations/                     # Embedded 000001..000007 up/down SQL migrations
├── docs/                           # ARCHITECTURE.md, API_CONTRACT.md, REQUIREMENTS_ANALYSIS.md, TOOL_CHOICES.md, openapi.yaml
├── docker-compose.yml              # Local PostgreSQL 16 container (port 5435)
├── Dockerfile                      # Multi-stage distroless static Go binary build
├── Makefile                        # run, build, test, test-race, vet, db-up, db-down
└── .env.example                    # Placeholder configuration template
```

---

## Local Setup & How to Run

### Prerequisites

- **Go** `1.25.1+`
- **Docker** (for local `postgres:16-alpine` via `docker-compose.yml` and integration tests)

### Environment Variables

Copy `.env.example` to `.env` before starting locally:

```bash
cp .env.example .env
```

| Variable Group | Variables | Purpose |
| :--- | :--- | :--- |
| **Core & Database** | `APP_ENV`, `PORT`, `LOG_LEVEL`, `LOG_FORMAT`, `DATABASE_URL`, `DB_MAX_CONNS`, `DB_MIN_CONNS`, `AUTO_MIGRATE` | Runtime profile (`local \| test \| prod`), HTTP bind port (`8080`), PostgreSQL DSN (`localhost:5435` locally), `pgxpool` sizing, and embedded SQL migration toggle |
| **CORS & JWT Auth** | `FRONTEND_URL`, `CORS_ALLOWED_ORIGINS`, `JWT_SECRET`, `ACCESS_TOKEN_TTL`, `REFRESH_TOKEN_TTL`, `REMEMBER_ME_TTL` | Allowed frontend origin(s), HS256 signing key (`>= 32` random bytes; placeholders rejected in `prod`), and token lifetimes |
| **Scheduler & Seed** | `SCHEDULING_ENABLED`, `SEED_ADMIN_ENABLED`, `SEED_ADMIN_EMAIL`, `SEED_ADMIN_PASSWORD` | Advisory-locked background jobs and initial admin seeding (`admin@paysplit.ng` / `AdminPaySplit123!` in local `.env.example`) |
| **Paystack Sandbox** | `PAYSTACK_BASE_URL`, `PAYSTACK_SECRET_KEY`, `PAYSTACK_WEBHOOK_SECRET` | Dedicated virtual accounts, bank directory & NUBAN lookup, outward bank transfers, and HMAC-SHA512 webhook verification |
| **Dojah Sandbox** | `DOJAH_BASE_URL`, `DOJAH_APP_ID`, `DOJAH_SECRET_KEY`, `DOJAH_WEBHOOK_SECRET` | Nigerian BVN/NIN verification and selfie liveness checks (deterministic sandbox fallback active when unset locally) |
| **Email (`Brevo` / `Resend`)** | `BREVO_BASE_URL`, `BREVO_API_KEY`, `BREVO_SENDER_EMAIL`, `BREVO_SENDER_NAME`, `RESEND_API_KEY`, `RESEND_FROM_EMAIL` | Transactional OTP, password reset, payday reminder, and monthly split summary emails over HTTPS |

### Step-by-Step Startup

1. **Clone the repository and download Go modules:**
   ```bash
   git clone https://github.com/shakourllahfashola-dev/paysplit-backend.git
   cd paysplit-backend
   go mod download
   ```
2. **Start local PostgreSQL 16 (host port `5435`):**
   ```bash
   docker compose up -d
   ```
3. **Configure `.env` and export variables into your shell:**
   ```bash
   cp .env.example .env
   set -a && source .env && set +a
   ```
4. **Run the Go API (`http://localhost:8080`):**
   ```bash
   go run ./cmd/api
   ```
   Embedded migrations `000001`–`000007` apply automatically on startup (`AUTO_MIGRATE=true`), and when `SEED_ADMIN_ENABLED=true`, an admin account (`admin@paysplit.ng` / `AdminPaySplit123!`) is seeded for local testing.
5. **(Optional) Build and launch the compiled binary (`make build`):**
   ```bash
   go build -o bin/paysplit-api ./cmd/api
   ./bin/paysplit-api
   ```
6. **Verify local endpoints:**
   ```bash
   curl http://localhost:8080/api/v1/system/health
   curl http://localhost:8080/healthz
   curl http://localhost:8080/readyz
   curl http://localhost:8080/openapi.yaml
   ```

### Running Tests & Verification

```bash
go vet ./...
TEST_DATABASE_URL="postgres://paysplit:paysplit@localhost:5435/paysplit?sslmode=disable" \
  go test -race -count=1 -cover ./...
go build -o bin/paysplit-api ./cmd/api
```

### Deployment (Koyeb Free Tier + Supabase PostgreSQL)

- Multi-stage [`Dockerfile`](Dockerfile) builds with `golang:1.25-alpine` (`CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/paysplit-api ./cmd/api`) onto `gcr.io/distroless/static-debian12:nonroot`, running on port `8080` as a non-root user.
- Koyeb health probes target `/healthz` and `/readyz` (plus public `/api/v1/system/health`).
- Production (`APP_ENV=prod`) connects to Supabase's **Supavisor IPv4 Session Pooler (`:5432`)** rather than Transaction Pooler (`:6543`) so advisory-locked migrations and `pg_try_advisory_xact_lock` background workers remain connection-safe.

---

## Tool-Choice Writeup: Languages, Frameworks, Sandboxes, Platforms & Tools

> Detailed architectural rationale and comparisons are also maintained in [`docs/TOOL_CHOICES.md`](docs/TOOL_CHOICES.md) and [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md).

### 1. Languages

| Choice | Why We Chose It |
| :--- | :--- |
| **Go 1.25.1** | Compiles to a single static binary (`CGO_ENABLED=0`) with tiny idle/peak RAM and instant container cold wake-up on 512 MB free-tier hosts, explicit error handling, goroutine concurrency, and deterministic `int64` kobo / `int32` basis-point math. |
| **SQL / PostgreSQL** | Enforces ACID transaction atomicity, pessimistic `SELECT ... FOR UPDATE` row locks, unique idempotency keys, and `CHECK` double-entry ledger invariants directly in the database engine. |
| **TypeScript 5.8 (`strict: true`)** _(Frontend)_ | Consumes `/openapi.yaml` directly via `openapi-typescript` with `noUncheckedIndexedAccess: true` so API contract changes surface immediately at compile time without `any` casts. |

### 2. Frameworks & Core Libraries

| Choice | Why We Chose It |
| :--- | :--- |
| **`net/http` + `github.com/go-chi/chi/v5`** | Idiomatic, lightweight Go HTTP routing with clean per-route RBAC middleware (`RoleCustomer` / `RoleAdmin`), structured `slog` access logging, CORS allowlisting, and zero framework lock-in. |
| **`github.com/jackc/pgx/v5` (`pgxpool`) + Embedded SQL Migrations** | High-performance native PostgreSQL driver with full control over `ReadCommitted` ACID transactions, `SELECT ... FOR UPDATE`, and embedded sequential `000001..000007` migrations (`embed.FS`). |
| **PostgreSQL Advisory Locks + In-Process TTL Cache + `golang.org/x/time/rate`** | Eliminates external Redis operational cost on free-tier hosting: `pg_try_advisory_xact_lock` coordinates background workers, bounded TTL cache stores Paystack banks/NUBAN lookups, and keyed token buckets rate-limit sensitive endpoints. |
| **`github.com/go-pdf/fpdf` + Formula-Safe `encoding/csv`** | Generates deterministic PDF transaction receipts and account statements in pure Go (no headless Chromium or heavy JVM memory overhead), while CSV exports neutralize spreadsheet formula injection (`=`, `+`, `-`, `@`). |
| **Next.js 16 (App Router) + Tailwind CSS v4 + TanStack Query v5** _(Frontend)_ | Delivers server-rendered shells, a same-origin `/api/proxy/*` BFF storing JWTs in `HttpOnly; SameSite=Lax` cookies, WCAG 2.2 AA accessible Radix UI components, and deterministic financial cache invalidation. |

### 3. External Sandboxes & Integrations

| Sandbox / Provider | Why We Chose It |
| :--- | :--- |
| **Paystack (Test Mode)** | Standard Nigerian payment infrastructure providing Dedicated Virtual Accounts (DVA), Nigerian bank directory & 10-digit NUBAN resolution, idempotent outward bank transfers, and HMAC-SHA512 signed webhooks behind `domain.PaymentGateway`. |
| **Dojah (Sandbox) + International Port** | Dedicated African KYC sandbox supporting Nigerian BVN/NIN verification and selfie liveness checks behind `domain.KYCVerifier` + `RegionRouter`, complemented by an International document path and Admin manual compliance review. |
| **Brevo (Free Tier HTTPS API) + Resend Fallback** | Free PaaS containers block raw SMTP ports, and Resend's free unverified-domain sandbox restricts recipient delivery to the account owner's email. Brevo's `/v3/smtp/email` HTTPS API enables real branded OTP and split-notification delivery from a verified sender address to **any reviewer's inbox** without buying a custom domain, while keeping Resend supported behind `RoutingSender`. |

### 4. Hosting & Database Platforms (Free Tier)

| Platform | Why We Chose It |
| :--- | :--- |
| **Koyeb Free Tier** _(Backend Distroless Container)_ | Hosts our static Go 1.25 binary (`gcr.io/distroless/static-debian12:nonroot`) at `https://app-paysplit-api.cloud.mistral.run` with custom TLS and `/healthz` / `/readyz` probes at zero cost inside 512 MB RAM. |
| **Supabase Free Tier** _(Managed PostgreSQL)_ | Managed PostgreSQL (`eu-west-1`) accessed via **Supavisor IPv4 Session Pooler (`:5432`)** — chosen explicitly over Transaction Pooler (`:6543`, which breaks advisory locks and session-level features). |
| **Vercel Free Tier** _(Frontend + BFF)_ | Zero-cost global edge hosting for `https://app-paysplit.vercel.app` with serverless BFF Route Handlers (`maxDuration = 60`) bridging free-tier cold wake-ups cleanly. |

### 5. Developer, Contract & Quality Tools

| Tool | Why We Chose It |
| :--- | :--- |
| **OpenAPI 3.1 (`docs/openapi.yaml`) + `openapi-typescript`** | Serves live OpenAPI 3.1 contracts (`GET /openapi.yaml`) that directly generate the frontend's TypeScript definitions (`src/lib/api/schema.d.ts`). |
| **`go test -race -cover` + `go vet` + `httptest`** | Tests kobo/bps math, JWT/HMAC/masking security, rate limiting, and live PostgreSQL 16 ledger locking & split execution with Go's race detector enabled. |
| **Vitest + React Testing Library + Playwright + `@axe-core/playwright`** | Verifies frontend financial formatting, BFF cookie/retry behavior, end-to-end customer & admin journeys against the compiled Go binary, and automated WCAG 2.2 AA compliance. |
| **Docker Compose + `Makefile`** | Ensures one-command local PostgreSQL 16 provisioning (`port 5435`) and consistent build/test/vet targets across developer machines. |
