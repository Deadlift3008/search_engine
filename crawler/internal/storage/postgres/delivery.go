package postgres

import (
	"context"
	"time"
)

// Delivery is one page handed to a caller until it is acked or failed.
type Delivery struct {
	ID      int64
	URL     string
	HTML    string
	Attempt int
}

// Ref identifies one leased delivery by the attempt returned from Deliver.
type Ref struct {
	ID      int64
	Attempt int
}

// Deliver leases up to limit pages that are still waiting to be handed out.
// Concurrent callers receive different rows. Attempt is the value after this hand-out.
func (s *Store) Deliver(ctx context.Context, limit, maxAttempts int) ([]Delivery, error) {
	rows, err := s.pool.Query(ctx, `
		UPDATE pages SET
			delivery_status = 'leased',
			leased_at = now(),
			delivery_attempts = delivery_attempts + 1
		WHERE id IN (
			SELECT id FROM pages
			WHERE delivery_status IN ('pending', 'failed')
				AND delivery_attempts < $2
			ORDER BY id
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id, url, html, delivery_attempts
	`, limit, maxAttempts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var pages []Delivery
	for rows.Next() {
		var page Delivery
		if err := rows.Scan(&page.ID, &page.URL, &page.HTML, &page.Attempt); err != nil {
			return nil, err
		}
		pages = append(pages, page)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return pages, nil
}

// Ack marks leased pages as delivered when the attempt still matches.
// A late ack for an older attempt updates nothing.
func (s *Store) Ack(ctx context.Context, refs []Ref) error {
	return s.finish(ctx, refs, 0, true)
}

// Fail releases leased pages. A page that has used its last attempt is exhausted.
func (s *Store) Fail(ctx context.Context, refs []Ref, maxAttempts int) error {
	return s.finish(ctx, refs, maxAttempts, false)
}

func (s *Store) finish(ctx context.Context, refs []Ref, maxAttempts int, ack bool) error {
	if len(refs) == 0 {
		return nil
	}
	ids := make([]int64, len(refs))
	attempts := make([]int64, len(refs))
	for i, ref := range refs {
		ids[i] = ref.ID
		attempts[i] = int64(ref.Attempt)
	}
	var err error
	if ack {
		_, err = s.pool.Exec(ctx, `
			UPDATE pages AS p SET
				delivery_status = 'delivered',
				delivered_at = now(),
				leased_at = NULL
			FROM unnest($1::bigint[], $2::bigint[]) AS v(id, attempt)
			WHERE p.id = v.id
				AND p.delivery_attempts = v.attempt
				AND p.delivery_status = 'leased'
		`, ids, attempts)
		return err
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE pages AS p SET
			delivery_status = CASE
				WHEN p.delivery_attempts >= $3 THEN 'exhausted'
				ELSE 'failed'
			END,
			leased_at = NULL
		FROM unnest($1::bigint[], $2::bigint[]) AS v(id, attempt)
		WHERE p.id = v.id
			AND p.delivery_attempts = v.attempt
			AND p.delivery_status = 'leased'
	`, ids, attempts, maxAttempts)
	return err
}

// ExportPage is one stored page returned without a lease.
type ExportPage struct {
	ID   int64
	URL  string
	HTML string
}

// Export returns stored pages with id greater than afterID, ordered by id.
func (s *Store) Export(ctx context.Context, afterID int64, limit int) ([]ExportPage, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, url, html
		FROM pages
		WHERE id > $1
		ORDER BY id
		LIMIT $2
	`, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var pages []ExportPage
	for rows.Next() {
		var page ExportPage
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

// Reap returns expired leases to the queue, or exhausts them when no attempts remain.
func (s *Store) Reap(ctx context.Context, lease time.Duration, maxAttempts int) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE pages SET
			delivery_status = CASE
				WHEN delivery_attempts >= $2 THEN 'exhausted'
				ELSE 'pending'
			END,
			leased_at = NULL
		WHERE delivery_status = 'leased'
			AND leased_at < now() - $1::interval
	`, lease, maxAttempts)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
