-- =============================================================================
-- donation_db - Migration 0002: Donation Expiry & Webhook State Machine Audit
-- =============================================================================

ALTER TABLE donations
    ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ NOT NULL DEFAULT (NOW() + INTERVAL '24 hours');

CREATE INDEX IF NOT EXISTS idx_donations_pending_expires
    ON donations (expires_at ASC)
    WHERE status = 'PENDING';

ALTER TABLE payment_webhook_logs
    ADD COLUMN IF NOT EXISTS processing_status VARCHAR(20) NOT NULL DEFAULT 'PROCESSED'
        CHECK (processing_status IN ('RECEIVED', 'PROCESSED', 'IGNORED', 'FAILED')),
    ADD COLUMN IF NOT EXISTS error_message TEXT;
