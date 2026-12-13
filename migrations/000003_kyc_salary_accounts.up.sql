CREATE TABLE IF NOT EXISTS kyc_verifications (
    id                 UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id            UUID         NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    region_code        VARCHAR(16)  NOT NULL,
    provider_name      VARCHAR(32)  NOT NULL,
    id_type            VARCHAR(32)  NOT NULL CHECK (id_type IN ('BVN', 'NIN', 'PASSPORT', 'DRIVERS_LICENSE')),
    id_masked          VARCHAR(64)  NOT NULL,
    id_hash            VARCHAR(64)  NOT NULL,
    provider_reference VARCHAR(128) NULL,
    status             VARCHAR(32)  NOT NULL CHECK (
        status IN (
            'NOT_STARTED',
            'IN_PROGRESS',
            'PENDING_REVIEW',
            'ACTION_REQUIRED',
            'APPROVED',
            'REJECTED',
            'RE_VERIFICATION_REQUIRED'
        )
    ),
    liveness_passed    BOOLEAN      NOT NULL DEFAULT FALSE,
    liveness_reference VARCHAR(128) NULL,
    failure_reason     VARCHAR(500) NULL,
    verified_at        TIMESTAMPTZ  NULL,
    created_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_kyc_verifications_user_created
    ON kyc_verifications (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_kyc_verifications_provider_ref
    ON kyc_verifications (provider_reference);

CREATE TABLE IF NOT EXISTS salary_accounts (
    id                     UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id                UUID         NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    provider_name          VARCHAR(32)  NOT NULL,
    provider_customer_code VARCHAR(128) NULL,
    provider_account_id    VARCHAR(128) NULL,
    bank_name              VARCHAR(120) NOT NULL,
    account_number         VARCHAR(32)  NOT NULL UNIQUE,
    account_name           VARCHAR(200) NOT NULL,
    currency_code          VARCHAR(3)   NOT NULL DEFAULT 'NGN',
    status                 VARCHAR(24)  NOT NULL CHECK (status IN ('PENDING', 'ACTIVE', 'SUSPENDED')),
    employer_name          VARCHAR(150) NULL,
    expected_salary_minor  BIGINT       NULL CHECK (expected_salary_minor >= 0),
    expected_salary_day    SMALLINT     NULL CHECK (expected_salary_day BETWEEN 1 AND 31),
    provisioned_at         TIMESTAMPTZ  NULL,
    created_at             TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at             TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);
