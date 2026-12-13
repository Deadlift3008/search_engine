// Package postgres claims pages for indexing and records the outcome.
package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Page is one unindexed row claimed by a worker.
type Page struct {
	ID   int64
	URL  string
	HTML string
}

// Store reads and updates pages through a connection pool.
type Store struct {
	pool *pgxpool.Pool
}

// New returns a store that uses pool.
func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Claim marks up to batch rows as processing and returns them.
// Rows already indexed are skipped. A processing row is taken again only after lease.
// Concurrent claims receive different rows.
func (s *Store) Claim(ctx context.Context, batch int, lease time.Duration) ([]Page, error) {
	rows, err := s.pool.Query(ctx, `
		UPDATE pages SET processing_status = 'processing', processing_started_at = now()
		WHERE id IN (
			SELECT id FROM pages
			WHERE indexed_at IS NULL
				AND (
					processing_status IN ('pending', 'failed')
					OR (processing_status = 'processing'
						AND processing_started_at < now() - $2::interval)
				)
			ORDER BY id
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id, url, html
	`, batch, lease)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var pages []Page
	for rows.Next() {
		var page Page
		if err := rows.Scan(&page.ID, &page.URL, &page.HTML); err != nil {
			return nil, err
		}
		pages = append(pages, page)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return pages, nil
}

// MarkIndexed records that these documents are stored in Elasticsearch.
func (s *Store) MarkIndexed(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE pages
		SET processing_status = 'indexed', indexed_at = now(), processing_started_at = NULL
		WHERE id = ANY($1)
	`, ids)
	return err
}

// MarkFailed returns these rows to the queue. indexed_at stays empty.
func (s *Store) MarkFailed(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE pages
		SET processing_status = 'failed', processing_started_at = NULL
		WHERE id = ANY($1) AND indexed_at IS NULL
	`, ids)
	return err
}
