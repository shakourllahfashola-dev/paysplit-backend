CREATE TABLE IF NOT EXISTS ledger_accounts (
    id            UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       UUID        NULL REFERENCES users(id) ON DELETE CASCADE,
    account_type  VARCHAR(32) NOT NULL CHECK (
        account_type IN (
            'PROVIDER_SETTLEMENT',
            'USER_SALARY',
            'USER_WALLET',
            'USER_PENDING_PAYOUT',
            'PAYOUT_CLEARING',
            'PLATFORM_FEE'
        )
    ),
    reference_id  UUID        NULL,
    currency_code VARCHAR(3)  NOT NULL DEFAULT 'NGN',
    allow_negative BOOLEAN    NOT NULL DEFAULT FALSE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_ledger_system_account
    ON ledger_accounts (account_type, currency_code)
    WHERE user_id IS NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uq_ledger_user_salary_account
    ON ledger_accounts (user_id, account_type, currency_code)
    WHERE account_type = 'USER_SALARY';

CREATE UNIQUE INDEX IF NOT EXISTS uq_ledger_user_pending_payout
    ON ledger_accounts (user_id, account_type, currency_code)
    WHERE account_type = 'USER_PENDING_PAYOUT';

CREATE UNIQUE INDEX IF NOT EXISTS uq_ledger_user_wallet_account
    ON ledger_accounts (reference_id)
    WHERE account_type = 'USER_WALLET' AND reference_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS ledger_transactions (
    id               UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key  VARCHAR(128) NOT NULL UNIQUE,
    transaction_type VARCHAR(40)  NOT NULL CHECK (
        transaction_type IN (
            'SALARY_DEPOSIT',
            'SPLIT_ALLOCATION',
            'SPLIT_PAYOUT_HOLD',
            'SPLIT_PAYOUT_SETTLED',
            'SPLIT_PAYOUT_REVERSED',
            'WALLET_MOVE_TO_SALARY',
            'MANUAL_ADJUSTMENT'
        )
    ),
    description      VARCHAR(255) NOT NULL,
    reference_code   VARCHAR(64)  NOT NULL UNIQUE,
    metadata         JSONB        NOT NULL DEFAULT '{}'::jsonb,
    created_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS ledger_entries (
    id             UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    transaction_id UUID        NOT NULL REFERENCES ledger_transactions(id) ON DELETE RESTRICT,
    account_id     UUID        NOT NULL REFERENCES ledger_accounts(id) ON DELETE RESTRICT,
    direction      VARCHAR(6)  NOT NULL CHECK (direction IN ('DEBIT', 'CREDIT')),
    amount_minor   BIGINT      NOT NULL CHECK (amount_minor > 0),
    currency_code  VARCHAR(3)  NOT NULL DEFAULT 'NGN',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_ledger_entries_account_created
    ON ledger_entries (account_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_ledger_entries_transaction
    ON ledger_entries (transaction_id);

CREATE TABLE IF NOT EXISTS wallets (
    id                  UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id             UUID         NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name                VARCHAR(80)  NOT NULL,
    category            VARCHAR(32)  NOT NULL CHECK (
        category IN (
            'SAVINGS',
            'EMERGENCY',
            'RENT',
            'BILLS',
            'EDUCATION',
            'TRAVEL',
            'INVESTMENT',
            'OTHER'
        )
    ),
    description         VARCHAR(240) NULL,
    accent_color        VARCHAR(16)  NOT NULL DEFAULT '#2689D4',
    target_amount_minor BIGINT       NULL CHECK (target_amount_minor IS NULL OR target_amount_minor > 0),
    ledger_account_id   UUID         NOT NULL UNIQUE REFERENCES ledger_accounts(id) ON DELETE RESTRICT,
    archived            BOOLEAN      NOT NULL DEFAULT FALSE,
    created_at          TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_wallets_active_name
    ON wallets (user_id, LOWER(name))
    WHERE archived = FALSE;

CREATE INDEX IF NOT EXISTS idx_wallets_user_archived_created
    ON wallets (user_id, archived, created_at DESC);

CREATE TABLE IF NOT EXISTS beneficiaries (
    id                      UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id                 UUID         NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name                    VARCHAR(120) NOT NULL,
    bank_code               VARCHAR(32)  NOT NULL,
    bank_name               VARCHAR(120) NOT NULL,
    account_number          VARCHAR(20)  NOT NULL,
    account_name            VARCHAR(200) NOT NULL,
    category                VARCHAR(32)  NOT NULL,
    narration               VARCHAR(120) NULL,
    provider_recipient_code VARCHAR(128) NULL,
    status                  VARCHAR(24)  NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'PAUSED', 'DELETED')),
    created_at              TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_beneficiaries_active_account
    ON beneficiaries (user_id, bank_code, account_number)
    WHERE status <> 'DELETED';

CREATE INDEX IF NOT EXISTS idx_beneficiaries_user_status_created
    ON beneficiaries (user_id, status, created_at DESC);
