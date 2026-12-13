CREATE TABLE IF NOT EXISTS notifications (
    id         UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    UUID         NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    type       VARCHAR(48)  NOT NULL,
    title      VARCHAR(140) NOT NULL,
    message    VARCHAR(500) NOT NULL,
    action_url VARCHAR(255) NULL,
    metadata   JSONB        NOT NULL DEFAULT '{}'::jsonb,
    read_at    TIMESTAMPTZ  NULL,
    created_at TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_notifications_user_created
    ON notifications (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_notifications_user_unread
    ON notifications (user_id, read_at)
    WHERE read_at IS NULL;

CREATE TABLE IF NOT EXISTS notification_preferences (
    user_id               UUID        PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    email_salary_received BOOLEAN     NOT NULL DEFAULT TRUE,
    email_split_completed BOOLEAN     NOT NULL DEFAULT TRUE,
    email_transfer_failed BOOLEAN     NOT NULL DEFAULT TRUE,
    email_payday_reminder BOOLEAN     NOT NULL DEFAULT TRUE,
    email_monthly_summary BOOLEAN     NOT NULL DEFAULT TRUE,
    in_app_enabled        BOOLEAN     NOT NULL DEFAULT TRUE,
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
