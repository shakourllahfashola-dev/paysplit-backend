# PaySplit — Tool, Sandbox, Platform & Architecture Choices (`paysplit-backend`)

This required deliverable records and justifies every **language**, **framework**, **external sandbox**, **hosting/database platform**, and **developer tool** used across **PaySplit** ([`shakourllahfashola-dev/paysplit-backend`](https://github.com/shakourllahfashola-dev/paysplit-backend) and [`shakourllahfashola-dev/paysplit-frontend`](https://github.com/shakourllahfashola-dev/paysplit-frontend)).

---

## 1. Languages

### Go 1.25.1 — Backend Core, Double-Entry Ledger & Split Engine

- **Why chosen:** Produces a single statically linked binary (`CGO_ENABLED=0`) with minimal RAM footprint and near-instant container startup on Koyeb's 512 MB free tier, while keeping concurrency, timeouts, context cancellation, and error paths explicit.
- **Financial safety:** Native 64-bit `int64` integers (`domain/money`) model minor units (`kobo`) and `int32` basis points (`1–10,000 bps`) deterministically using `math/big` floor division with zero floating-point rounding drift.

### SQL (PostgreSQL) — Relational Ledger & Locking

- **Why chosen:** Salary splitting and double-entry accounting require true relational ACID transactions, pessimistic row locking (`SELECT ... FOR UPDATE`), unique idempotency constraints, sorted-UUID deadlock prevention (`SortUUIDs`), and database-enforced ledger invariants.

### TypeScript 5.8 (`strict: true`, `noUncheckedIndexedAccess: true`) — Frontend & BFF

- **Why chosen:** Eliminates runtime `undefined` errors and enforces compile-time contract sync against OpenAPI-generated types (`openapi-typescript`) with zero `any` casts.

---

## 2. Frameworks & Core Libraries

### `net/http` + `github.com/go-chi/chi/v5` (Modular Monolith + Hexagonal Ports)

- **Why chosen over heavyweight frameworks or microservices:** `chi/v5` composes cleanly with Go's standard `net/http` handler signatures while providing ergonomic route grouping for portal RBAC (`RoleCustomer` vs `RoleAdmin`), trace ID injection, structured `slog` request logging, panic recovery, CORS allowlisting, and RFC 9457 `application/problem+json` error serialization. Structuring the backend as a **Modular Monolith** keeps salary deposits, rule locking, double-entry postings, and idempotency records inside a single PostgreSQL ACID transaction without microservice network or memory overhead on free-tier infrastructure.

### `github.com/jackc/pgx/v5` (`pgxpool`) + Embedded SQL Migrations (`migrations/000001..000007`)

- **Why chosen over an ORM:** Direct SQL via `pgx/v5` gives explicit control over `ReadCommitted` transactions, `SELECT ... FOR UPDATE` row locks, and PostgreSQL-specific advisory locks (`pg_try_advisory_xact_lock`), while embedded sequential `up`/`down` SQL migrations guarantee identical schemas across local Docker and Supabase production.

### PostgreSQL Advisory Locks + Bounded TTL Cache + `golang.org/x/time/rate` (Zero-Redis Operational Stack)

- **Why chosen over Redis:** Free-tier deployments benefit from eliminating extra stateful services:
  - **Advisory-Locked Scheduler (`internal/platform/scheduler`):** Uses `pg_try_advisory_xact_lock` to ensure `reconcile_pending_transfers`, `recover_stuck_splits`, `upcoming_salary_reminders`, and `monthly_split_summaries` never double-execute across restarts or multiple instances.
  - **TTL Cache (`internal/platform/cache`):** Bounded in-memory cache for Paystack bank lists and NUBAN lookups.
  - **Token-Bucket Rate Limiter (`golang.org/x/time/rate`):** Per-key rate limiting protecting registration, OTP verification/resends, login, password reset, and manual `Run Now` split endpoints.

### Pure-Go `github.com/go-pdf/fpdf` + Formula-Safe `encoding/csv`

- **Why chosen over Puppeteer / Headless Chromium:** Generating transaction receipts and account statements natively in Go via `fpdf` uses negligible memory and zero external binaries (whereas headless Chromium would exceed Koyeb's 512 MB RAM ceiling), while our CSV exporter neutralizes spreadsheet formula-injection prefixes (`=`, `+`, `-`, `@`).

### Next.js 16 (App Router) + React 19 + Tailwind CSS v4 + TanStack Query v5 + Zod v4 (Frontend)

- **Why chosen:** Provides server-rendered shells, an isolated `src/proxy.ts` portal guard, and a same-origin `/api/proxy/[...path]` BFF Route Handler layer storing JWTs exclusively in `HttpOnly; SameSite=Lax` cookies (`ps_session` for customers, `ps_admin_session` for admins) — avoiding both `localStorage` XSS exposure and cross-site third-party cookie blocks between Vercel and Koyeb.

---

## 3. External Sandboxes & Integrations (Behind Hexagonal Ports)

Every vendor sits behind a clean Go interface (`PaymentGateway`, `KYCVerifier`, `EmailSender`) in `internal/domain/ports.go` so domain services remain vendor-agnostic and testable via `httptest.Server`:

- **Paystack (Test Mode Sandbox):** Chosen for Nigerian payment rails — Dedicated Virtual Account (DVA) provisioning, Nigerian bank directory & 10-digit NUBAN account-name resolution, HMAC-SHA512 verified webhook ingestion (`webhook_events`), and idempotent outward bank transfers (`PENDING_PAYOUT` -> `COMPLETED`/`REVERSED`), plus an isolated Admin Test Pay-In simulator for deterministic end-to-end testing.
- **Dojah (Sandbox) + International Port:** Chosen for Nigerian BVN and NIN verification plus selfie/liveness checks routed through `kyc.RegionRouter`, storing only masked identifiers and salted SHA-256 hashes, alongside an International Passport/Driver's License upload flow backed by Admin manual compliance review.
- **Brevo (Free Tier HTTPS REST API) + Resend Fallback:** Cloud PaaS providers block outbound SMTP ports, and Resend's free unverified-domain tier only allows sending to the account owner's email address. Brevo's `/v3/smtp/email` HTTPS API allows a verified individual sender email to deliver real branded OTP, password-reset, payday-reminder, and split-summary emails to **any reviewer's inbox** without purchasing a custom DNS domain, while keeping Resend and structured dev logs wired behind `email.RoutingSender`.

---

## 4. Hosting & Database Platforms (Free Tier)

- **Koyeb Free Tier (`https://app-paysplit-api.cloud.mistral.run`):** Hosts the containerized Go 1.25 API with custom TLS and `/healthz` / `/readyz` probes. Our multi-stage [`Dockerfile`](../Dockerfile) compiles a stripped static binary (`CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w"`) into `gcr.io/distroless/static-debian12:nonroot`, achieving fast cold starts and minimal memory usage inside 512 MB RAM.
- **Supabase Free Tier (PostgreSQL via Supavisor IPv4 Session Pooler `:5432`):** Chosen for managed PostgreSQL persistence (`eu-west-1`). Port `5432` (Session Mode) is used strictly instead of Transaction Mode (`:6543`), which breaks advisory-locked embedded migrations and `pg_try_advisory_xact_lock` scheduler coordination.
- **Vercel Free Tier (`https://app-paysplit.vercel.app`):** Hosts the Next.js 16 web application and BFF proxy (`maxDuration = 60`), including automatic 45s upstream timeout and `2.5s` transient `GET` wake-up retry handling.

---

## 5. Developer, Contract & Testing Tools

- **OpenAPI 3.1 (`docs/openapi.yaml`) + `openapi-typescript`:** Serves live OpenAPI 3.1 specs (`GET /openapi.yaml`) consumed directly by the frontend (`pnpm api:types`) to prevent DTO drift.
- **`go test -race -cover` + `go vet` + `httptest`:** Verifies double-entry ledger math, `SortUUIDs` concurrency, embedded migrations, provider adapters, and live PostgreSQL 16 integration suites with the race detector enabled.
- **Docker Compose + `Makefile` + Vitest + Playwright + `@axe-core/playwright`:** Provides reproducible local PostgreSQL 16 containers (`port 5435`), frontend unit/BFF tests, full-stack E2E journeys, and automated WCAG 2.2 AA accessibility audits.

See [`shakourllahfashola-dev/paysplit-frontend/docs/TOOL_CHOICES.md`](https://github.com/shakourllahfashola-dev/paysplit-frontend/blob/main/docs/TOOL_CHOICES.md) for the companion frontend perspective.
