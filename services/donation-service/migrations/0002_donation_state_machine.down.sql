DROP INDEX IF EXISTS idx_donations_pending_expires;
ALTER TABLE donations DROP COLUMN IF EXISTS expires_at;
ALTER TABLE payment_webhook_logs
    DROP COLUMN IF EXISTS error_message,
    DROP COLUMN IF EXISTS processing_status;
