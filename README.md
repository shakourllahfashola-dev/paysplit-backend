# PaySplit Backend (Go + PostgreSQL)

PaySplit's core API service engineered in idiomatic Go (`net/http`, `chi/v5`, `pgx/v5`) backed by PostgreSQL 16. It powers customer onboarding, identity verification, virtual salary accounts, double-entry ledger accounting, deterministic priority-based salary splitting, webhook reconciliation, and an isolated Admin Operations Portal.

---

## 1. Core Financial & Security Invariants

1. **Minor-Unit Integer Accounting:** All monetary amounts are stored and computed in exact integer minor units (`kobo` for `NGN`). Percentage splits use basis points (`1–10000` bps) with deterministic integer floor division.
2. **Double-Entry Ledger:** Every financial mutation posts a balanced `ledger_transactions` + `ledger_entries` group (`>= 2` entries, matching currency, `SUM(DEBIT) == SUM(CREDIT)`, unique idempotency key & `TX-...` reference code).
3. **Three-Phase Split Engine:**
   - **Phase A (ACID Transaction):** Acquires `SELECT ... FOR UPDATE` on the salary deposit, evaluates active `SPLIT_RULES` sequentially by priority, skips lower-priority rules that exceed remaining balance with explicit reason codes, posts internal `WALLET` transfers atomically, and reserves external `BENEFICIARY` payouts into `PENDING_PAYOUT`.
   - **Phase B (Outside DB Lock):** Dispatches external bank transfers cleanly with idempotent provider references.
   - **Phase C (Idempotent Settlement):** Signed Paystack webhooks (`HMAC-SHA512`) or scheduled reconciliation finalize transfers (`COMPLETED`) or reverse held funds (`FAILED`/`REVERSED`) safely.
4. **Returned-Funds Exclusion:** Funds returned from an internal Wallet to the Salary Account remain spendable liquidity and are excluded from future automatic or manual `Run Now` re-splitting.
5. **Strict Portal Isolation & PII Protection:** Customer and Admin principals are enforced per route group (`RoleCustomer` vs `RoleAdmin`), KYC identity values (BVN/NIN) are SHA-256 hashed for duplicate checks and masked at rest/in DTOs, and passwords use BCrypt cost `12`.

---

## 2. Technology Stack

- **Language & Runtime:** Go `1.25.1`
- **HTTP Router & Middleware:** `github.com/go-chi/chi/v5` (CORS, structured `slog` access logging, recoverer, body size limits, token-bucket rate limiting via `golang.org/x/time/rate`)
- **Database & Migrations:** PostgreSQL 16 via `github.com/jackc/pgx/v5` (`pgxpool`) + embedded sequential SQL migrations (`migrations/000001..000007`)
- **Security & Auth:** `github.com/golang-jwt/jwt/v5` (HS256), `golang.org/x/crypto/bcrypt`, single-use SHA-256 OTP & opaque refresh token rotation with reuse detection
- **Exports & PDFs:** Pure Go `github.com/go-pdf/fpdf` statements/receipts + CSV export with spreadsheet formula-injection neutralization (`encoding/csv`)
- **Providers (Hexagonal Ports):** Paystack (NUBAN resolution, DVA provisioning, transfers, HMAC webhooks), Dojah (Nigeria BVN/NIN + international verification router), Brevo / Resend / dev log email router

---

## 3. Repository Architecture

```text
paysplit-backend/
├── cmd/api/main.go                 # Config loading, DB pool, migrations, scheduler, HTTP server & SIGTERM shutdown
├── internal/
│   ├── config/                     # Typed env loading & validation
│   ├── domain/                     # Entities, enums, port interfaces, minor-unit & bps math (domain/money)
│   ├── platform/
│   │   ├── cache/                  # Bounded TTL cache (banks, NUBAN resolution)
│   │   ├── db/                     # pgxpool, embedded SQL migrator, tx helper, sorted-UUID locking
│   │   ├── export/                 # Pure Go PDF receipts/statements + formula-safe CSV builder
│   │   ├── httpserver/             # chi router, OpenAPI endpoint, /healthz & /readyz, JSON decode helpers
│   │   ├── problem/                # RFC 9457 ProblemDetail error mapper & writer
│   │   ├── ratelimit/              # IP/keyed token bucket limiters
│   │   ├── scheduler/              # PostgreSQL advisory-locked cron background jobs
│   │   └── security/               # JWT manager, BCrypt, OTP/token hashing, HMAC, PII masking
│   ├── provider/                   # Paystack, Dojah/International KYC, Brevo/Resend email adapters
│   ├── repository/postgres/        # Parameterized SQL repositories (auth, kyc, ledger, destinations, splits, admin)
│   ├── service/                    # Business rules & orchestration
│   ├── handler/                    # HTTP handlers & RBAC middleware
│   └── app/                        # Application bootstrap & live PostgreSQL integration suites
├── migrations/                     # 000001..000007 up/down SQL files
├── docs/                           # ARCHITECTURE.md, API_CONTRACT.md, REQUIREMENTS_ANALYSIS.md, openapi.yaml
├── docker-compose.yml              # Local PostgreSQL 16 container (port 5435)
├── Dockerfile                      # Multi-stage distroless static binary build
└── .env.example                    # Placeholder configuration template
```

---

## 4. Prerequisites & Installation

- **Go:** `1.25.1+`
- **Docker:** Docker Desktop / Engine (for local PostgreSQL 16)
- **PostgreSQL 16:** Managed via `docker-compose.yml` (`paysplit:paysplit@localhost:5435/paysplit`)

```bash
cp .env.example .env
go mod download
```

---

## 5. Environment Setup (`.env.example`)

| Variable | Default / Purpose |
| :--- | :--- |
| `APP_ENV`, `PORT` | Runtime mode (`local \| test \| prod`) and HTTP bind port (`8080`) |
| `DATABASE_URL` | PostgreSQL DSN (e.g. `postgres://paysplit:paysplit@localhost:5435/paysplit?sslmode=disable`) |
| `AUTO_MIGRATE` | Automatically apply embedded SQL migrations on startup (`true`) |
| `CORS_ALLOWED_ORIGINS` | Allowed frontend origin(s), e.g. `http://localhost:3000` |
| `JWT_SECRET` | HS256 signing key (`>= 32` random bytes; placeholder rejected in `prod`) |
| `SCHEDULING_ENABLED` | Enable PostgreSQL advisory-locked background workers |
| `SEED_ADMIN_ENABLED` | Seed initial operations admin using `SEED_ADMIN_EMAIL` / `SEED_ADMIN_PASSWORD` |
| `PAYSTACK_*`, `DOJAH_*`, `BREVO_*`, `RESEND_*` | Regional banking, KYC, and transactional email credentials (deterministic sandbox fallbacks active when unset locally) |

---

## 6. Database Setup & Running the Backend

Start PostgreSQL 16:

```bash
docker compose up -d
```

Run the Go backend directly (auto-runs migrations `000001`–`000007` and binds `:8080`):

```bash
set -a && source .env && set +a
go run ./cmd/api
```

Or build and launch the production binary:

```bash
go build -o bin/paysplit-api ./cmd/api
./bin/paysplit-api
```

Verify health & live OpenAPI spec:

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
curl http://localhost:8080/api/v1/system/health
curl http://localhost:8080/openapi.yaml
```

---

## 7. Running Tests & Verification

```bash
go vet ./...
TEST_DATABASE_URL="postgres://paysplit:paysplit@localhost:5435/paysplit?sslmode=disable" \
  go test -race -count=1 -cover ./...
go build -o bin/paysplit-api ./cmd/api
```

---

## 8. API Documentation & Design Decisions

- **OpenAPI 3.1 Spec:** Served live at `GET /openapi.yaml` and tracked at [docs/openapi.yaml](docs/openapi.yaml).
- **Endpoint Reference:** [docs/API_CONTRACT.md](docs/API_CONTRACT.md)
- **System Design:** [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- **Key Decisions:**
  - Errors consistently serialize as RFC 9457 `application/problem+json` with field validation maps.
  - Background reconciliation (`reconcile_pending_transfers`, `recover_stuck_splits`, `upcoming_salary_reminders`, `monthly_split_summaries`) uses PostgreSQL advisory locks (`pg_try_advisory_xact_lock`) so multi-instance deployments never double-execute.
  - Multi-account transfers acquire sorted UUID lock ordering via `internal/platform/db` to eliminate deadlocks.
