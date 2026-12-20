-- +goose Up
-- Drop the indexer-owned columns when that migration was applied earlier.
DROP INDEX IF EXISTS pages_unindexed_idx;

ALTER TABLE pages DROP CONSTRAINT IF EXISTS pages_processing_status_check;

ALTER TABLE pages
    DROP COLUMN IF EXISTS indexed_at,
    DROP COLUMN IF EXISTS processing_started_at,
    DROP COLUMN IF EXISTS processing_status;

DROP TABLE IF EXISTS indexer_goose_version;

ALTER TABLE pages
    ADD COLUMN delivery_status TEXT NOT NULL DEFAULT 'pending',
    ADD COLUMN leased_at TIMESTAMP,
    ADD COLUMN delivery_attempts INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN delivered_at TIMESTAMP;

ALTER TABLE pages
    ADD CONSTRAINT pages_delivery_status_check
    CHECK (delivery_status IN ('pending', 'leased', 'failed', 'delivered', 'exhausted'));

CREATE INDEX pages_undelivered_idx ON pages (id)
    WHERE delivery_status IN ('pending', 'failed');

-- +goose Down
DROP INDEX IF EXISTS pages_undelivered_idx;

ALTER TABLE pages DROP CONSTRAINT IF EXISTS pages_delivery_status_check;

ALTER TABLE pages
    DROP COLUMN IF EXISTS delivered_at,
    DROP COLUMN IF EXISTS delivery_attempts,
    DROP COLUMN IF EXISTS leased_at,
    DROP COLUMN IF EXISTS delivery_status;
