# PaySplit Go Backend Architecture

## 1. Architectural Style
`paysplit-backend` is architected as an idiomatic Go **Modular Monolith with Hexagonal (Ports & Adapters) Boundaries**, backed by **PostgreSQL 16**.

- **Why Modular Monolith:** Double-entry ledger postings, row-level `SELECT ... FOR UPDATE` locks, split execution state, and idempotency keys must commit in a single ACID PostgreSQL transaction without distributed saga complexity.
- **Hexagonal Vendor Isolation:** Core domain logic and services depend solely on Go interfaces (`VerificationProvider`, `PaymentProvider`, `EmailProvider`), while external integrations (`Paystack`, `Dojah`, `Brevo`, `Resend`) live behind isolated HTTP adapters.

## 2. Package Layout
- `cmd/api/main.go`: Composition root, structured `slog` setup, DB connection & migrations, HTTP server startup, and graceful `SIGINT`/`SIGTERM` shutdown.
- `internal/config`: Typed environment configuration loading and startup validation.
- `internal/domain`: Pure domain models, enums, and overflow-safe integer minor-unit (`kobo`) / basis-point (`1..10,000`) arithmetic (`internal/domain/money`).
- `internal/platform/db`: Bounded `pgxpool`, `TxManager`, sorted-UUID lock ordering helper (`SortUUIDs`), and advisory-locked embedded SQL `Migrator`.
- `internal/platform/problem`: RFC 9457 `application/problem+json` error mapping with `traceId` correlation and `fieldErrors`.
- `internal/platform/security`: BCrypt (cost 12), password policy, HS256 JWT management, cryptographic OTP/opaque token generation, constant-time HMAC-SHA512/SHA256 verification, and PII masking.
- `internal/platform/ratelimit`: Thread-safe per-key token bucket rate limiter (`golang.org/x/time/rate`) with idle cleanup.
- `internal/platform/httpserver`: `chi/v5` router, trace ID, `slog` request logging, panic recovery, CORS allowlist, security headers, strict JSON decoding, and health probes (`/api/v1/system/health`, `/healthz`, `/readyz`).
- `migrations/`: Embedded versioned SQL migrations (`*.up.sql` / `*.down.sql`).

## 3. Financial & Concurrency Conventions
1. **Zero Floating Point:** All amounts use `int64` minor units (`kobo`); percentage rules use `int32` basis points (`10,000 = 100.00%`) with deterministic floor division (`math/big`).
2. **Deadlock-Free Locking:** Every multi-account ledger mutation sorts target account UUIDs ascending (`SortUUIDs`) before issuing `SELECT ... FOR UPDATE`.
3. **Three-Phase Split Execution:** Phase A locks balances/deposits and posts internal allocations + external payout holds in one ACID transaction; Phase B dispatches external Paystack HTTP transfers outside DB locks; Phase C reconciles settlement or compensating reversals via signed webhooks and PostgreSQL advisory-locked background jobs.

## 4. Testing Strategy
- **Unit Tests:** Pure Go tests (`go test -race ./...`) for money math, config validation, RFC 9457 serialization, security/JWT/HMAC/masking, rate limiting, migration parsing, and `httptest` router checks.
- **Integration Tests (Phase 2+):** Parameterized repository, transaction locking, and HTTP handler tests against PostgreSQL 16 + `httptest.Server` provider stubs.
