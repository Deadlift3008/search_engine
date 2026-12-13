-- +goose Up
ALTER TABLE pages ADD COLUMN IF NOT EXISTS depth INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pages ADD COLUMN IF NOT EXISTS parsed_at TIMESTAMP;

CREATE TABLE IF NOT EXISTS frontier (
    url TEXT PRIMARY KEY,
    depth INTEGER NOT NULL,
    published BOOLEAN NOT NULL DEFAULT FALSE
);

-- One row. The boolean primary key and the check reject a second state.
CREATE TABLE IF NOT EXISTS crawl_state (
    id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
    max_depth INTEGER NOT NULL,
    max_pages INTEGER NOT NULL,
    scheduled INTEGER NOT NULL DEFAULT 0
);

-- +goose Down
DROP TABLE IF EXISTS crawl_state;
DROP TABLE IF EXISTS frontier;
ALTER TABLE pages DROP COLUMN IF EXISTS parsed_at;
ALTER TABLE pages DROP COLUMN IF EXISTS depth;
