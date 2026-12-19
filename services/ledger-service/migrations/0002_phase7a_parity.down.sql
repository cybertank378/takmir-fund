DROP TABLE IF EXISTS bank_reconciliations;

ALTER TABLE journal_entries
    DROP COLUMN IF EXISTS rejection_reason,
    DROP COLUMN IF EXISTS rejected_at,
    DROP COLUMN IF EXISTS rejected_by;

ALTER TABLE funds
    DROP COLUMN IF EXISTS is_system,
    DROP COLUMN IF EXISTS description;
