-- +goose Up
ALTER TABLE pages
    ADD COLUMN processing_status TEXT NOT NULL DEFAULT 'pending',
    ADD COLUMN processing_started_at TIMESTAMP,
    ADD COLUMN indexed_at TIMESTAMP;

ALTER TABLE pages
    ADD CONSTRAINT pages_processing_status_check
    CHECK (processing_status IN ('pending', 'processing', 'failed', 'indexed'));

CREATE INDEX pages_unindexed_idx ON pages (id) WHERE indexed_at IS NULL;

-- +goose Down
DROP INDEX IF EXISTS pages_unindexed_idx;

ALTER TABLE pages DROP CONSTRAINT IF EXISTS pages_processing_status_check;

ALTER TABLE pages
    DROP COLUMN IF EXISTS indexed_at,
    DROP COLUMN IF EXISTS processing_started_at,
    DROP COLUMN IF EXISTS processing_status;
