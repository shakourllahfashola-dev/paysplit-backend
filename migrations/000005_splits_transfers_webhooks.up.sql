CREATE TABLE IF NOT EXISTS split_rules (
    id                 UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id            UUID         NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name               VARCHAR(100) NOT NULL,
    destination_type   VARCHAR(20)  NOT NULL CHECK (destination_type IN ('WALLET', 'BENEFICIARY')),
    destination_id     UUID         NOT NULL,
    allocation_type    VARCHAR(20)  NOT NULL CHECK (allocation_type IN ('FIXED', 'PERCENTAGE')),
    fixed_amount_minor BIGINT       NULL CHECK (fixed_amount_minor IS NULL OR fixed_amount_minor > 0),
    percentage_bps     INT          NULL CHECK (percentage_bps IS NULL OR (percentage_bps BETWEEN 1 AND 10000)),
    priority           SMALLINT     NOT NULL CHECK (priority BETWEEN 1 AND 10),
    status             VARCHAR(20)  NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('DRAFT', 'ACTIVE', 'PAUSED')),
    currency_code      VARCHAR(3)   NOT NULL DEFAULT 'NGN',
    created_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at         TIMESTAMPTZ  NULL,
    CONSTRAINT chk_split_rules_allocation_xor CHECK (
        (allocation_type = 'FIXED' AND fixed_amount_minor IS NOT NULL AND percentage_bps IS NULL)
        OR
        (allocation_type = 'PERCENTAGE' AND percentage_bps IS NOT NULL AND fixed_amount_minor IS NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_split_rules_one_per_destination
    ON split_rules (user_id, destination_type, destination_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_split_rules_eval
    ON split_rules (user_id, status, priority ASC, created_at ASC)
    WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS salary_deposits (
    id                       UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id                  UUID         NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    salary_account_id        UUID         NOT NULL REFERENCES salary_accounts(id) ON DELETE RESTRICT,
    provider_name            VARCHAR(32)  NOT NULL DEFAULT 'PAYSTACK',
    provider_reference       VARCHAR(128) NOT NULL UNIQUE,
    sender_name              VARCHAR(200) NOT NULL,
    amount_minor             BIGINT       NOT NULL CHECK (amount_minor > 0),
    unallocated_amount_minor BIGINT       NOT NULL CHECK (unallocated_amount_minor >= 0 AND unallocated_amount_minor <= amount_minor),
    currency_code            VARCHAR(3)   NOT NULL DEFAULT 'NGN',
    ledger_transaction_id    UUID         NOT NULL UNIQUE REFERENCES ledger_transactions(id) ON DELETE RESTRICT,
    status                   VARCHAR(24)  NOT NULL DEFAULT 'CONFIRMED' CHECK (status IN ('CONFIRMED', 'PARTIALLY_ALLOCATED', 'ALLOCATED')),
    received_at              TIMESTAMPTZ  NOT NULL,
    created_at               TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at               TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_salary_deposits_user_received
    ON salary_deposits (user_id, received_at DESC);

CREATE INDEX IF NOT EXISTS idx_salary_deposits_unallocated
    ON salary_deposits (user_id, unallocated_amount_minor)
    WHERE unallocated_amount_minor > 0;

CREATE TABLE IF NOT EXISTS split_executions (
    id                     UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id                UUID         NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    salary_deposit_id      UUID         NOT NULL REFERENCES salary_deposits(id) ON DELETE RESTRICT,
    trigger_type           VARCHAR(24)  NOT NULL CHECK (trigger_type IN ('AUTOMATIC_PAYIN', 'MANUAL_RUN_NOW')),
    idempotency_key        VARCHAR(128) NOT NULL UNIQUE,
    base_salary_minor      BIGINT       NOT NULL CHECK (base_salary_minor > 0),
    available_before_minor BIGINT       NOT NULL CHECK (available_before_minor >= 0),
    total_allocated_minor  BIGINT       NOT NULL DEFAULT 0 CHECK (total_allocated_minor >= 0),
    remainder_minor        BIGINT       NOT NULL DEFAULT 0 CHECK (remainder_minor >= 0),
    currency_code          VARCHAR(3)   NOT NULL DEFAULT 'NGN',
    status                 VARCHAR(32)  NOT NULL CHECK (status IN ('PENDING', 'IN_PROGRESS', 'COMPLETED', 'PARTIALLY_COMPLETED', 'FAILED')),
    failure_reason         VARCHAR(255) NULL,
    started_at             TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    completed_at           TIMESTAMPTZ  NULL,
    created_at             TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at             TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_split_executions_user_created
    ON split_executions (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_split_executions_deposit
    ON split_executions (salary_deposit_id);

CREATE INDEX IF NOT EXISTS idx_split_executions_status_updated
    ON split_executions (status, updated_at);

CREATE TABLE IF NOT EXISTS split_execution_items (
    id                                UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    execution_id                      UUID         NOT NULL REFERENCES split_executions(id) ON DELETE RESTRICT,
    split_rule_id                     UUID         NULL REFERENCES split_rules(id) ON DELETE SET NULL,
    rule_name_snapshot                VARCHAR(100) NOT NULL,
    destination_type                  VARCHAR(20)  NOT NULL CHECK (destination_type IN ('WALLET', 'BENEFICIARY')),
    destination_id                    UUID         NOT NULL,
    destination_name_snapshot         VARCHAR(200) NOT NULL,
    destination_subtitle_snapshot     VARCHAR(200) NOT NULL,
    allocation_type_snapshot          VARCHAR(20)  NOT NULL CHECK (allocation_type_snapshot IN ('FIXED', 'PERCENTAGE')),
    allocation_value_snapshot         BIGINT       NOT NULL,
    priority_snapshot                 SMALLINT     NOT NULL,
    requested_amount_minor            BIGINT       NOT NULL CHECK (requested_amount_minor >= 0),
    allocated_amount_minor            BIGINT       NOT NULL CHECK (allocated_amount_minor >= 0),
    available_at_evaluation_minor     BIGINT       NOT NULL CHECK (available_at_evaluation_minor >= 0),
    currency_code                     VARCHAR(3)   NOT NULL DEFAULT 'NGN',
    status                            VARCHAR(36)  NOT NULL CHECK (
        status IN (
            'COMPLETED',
            'PENDING_TRANSFER',
            'RETRYING',
            'SKIPPED_INSUFFICIENT_FUNDS',
            'FAILED',
            'REVERSED'
        )
    ),
    skip_or_failure_reason            VARCHAR(255) NULL,
    ledger_transaction_id             UUID         NULL REFERENCES ledger_transactions(id) ON DELETE RESTRICT,
    settlement_ledger_transaction_id  UUID         NULL REFERENCES ledger_transactions(id) ON DELETE RESTRICT,
    created_at                        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at                        TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_split_exec_items_order
    ON split_execution_items (execution_id, priority_snapshot ASC, created_at ASC);

CREATE TABLE IF NOT EXISTS external_transfers (
    id                          UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id                     UUID         NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    execution_id                UUID         NOT NULL REFERENCES split_executions(id) ON DELETE RESTRICT,
    execution_item_id           UUID         NOT NULL UNIQUE REFERENCES split_execution_items(id) ON DELETE RESTRICT,
    beneficiary_id              UUID         NOT NULL REFERENCES beneficiaries(id) ON DELETE RESTRICT,
    idempotency_key             VARCHAR(128) NOT NULL UNIQUE,
    provider_name               VARCHAR(32)  NOT NULL DEFAULT 'PAYSTACK',
    provider_reference          VARCHAR(128) NULL,
    bank_code                   VARCHAR(32)  NOT NULL,
    bank_name                   VARCHAR(120) NOT NULL,
    account_number_snapshot     VARCHAR(20)  NOT NULL,
    account_name_snapshot       VARCHAR(200) NOT NULL,
    narration                   VARCHAR(120) NULL,
    amount_minor                BIGINT       NOT NULL CHECK (amount_minor > 0),
    currency_code               VARCHAR(3)   NOT NULL DEFAULT 'NGN',
    status                      VARCHAR(24)  NOT NULL DEFAULT 'INITIATED' CHECK (status IN ('INITIATED', 'PENDING', 'RETRYING', 'SUCCESS', 'FAILED', 'REVERSED')),
    attempt_count               INT          NOT NULL DEFAULT 0,
    gateway_message             VARCHAR(255) NULL,
    hold_ledger_transaction_id  UUID         NOT NULL REFERENCES ledger_transactions(id) ON DELETE RESTRICT,
    final_ledger_transaction_id UUID         NULL REFERENCES ledger_transactions(id) ON DELETE RESTRICT,
    last_checked_at             TIMESTAMPTZ  NULL,
    settled_at                  TIMESTAMPTZ  NULL,
    created_at                  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at                  TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_external_transfers_status_updated
    ON external_transfers (status, updated_at);

CREATE INDEX IF NOT EXISTS idx_external_transfers_user_created
    ON external_transfers (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_external_transfers_provider_ref
    ON external_transfers (provider_reference)
    WHERE provider_reference IS NOT NULL;

CREATE TABLE IF NOT EXISTS webhook_events (
    id                UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    provider          VARCHAR(32)  NOT NULL,
    provider_event_id VARCHAR(160) NOT NULL,
    event_type        VARCHAR(80)  NOT NULL,
    payload_hash      VARCHAR(64)  NOT NULL,
    raw_payload       JSONB        NOT NULL,
    status            VARCHAR(24)  NOT NULL CHECK (status IN ('RECEIVED', 'PROCESSED', 'IGNORED', 'FAILED')),
    error_message     VARCHAR(255) NULL,
    received_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    processed_at      TIMESTAMPTZ  NULL,
    CONSTRAINT uq_webhook_provider_event UNIQUE (provider, provider_event_id)
);

CREATE INDEX IF NOT EXISTS idx_webhook_events_received
    ON webhook_events (received_at DESC);
