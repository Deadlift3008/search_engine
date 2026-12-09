package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// PageRecord is one stored HTML document plus the crawl limits needed to parse it.
type PageRecord struct {
	HTML     string
	Depth    int
	Parsed   bool
	MaxDepth int
}

// EnsureState inserts the shared crawl limits when the state row does not exist.
// A later start does not overwrite limits that another instance already stored.
func (s *Store) EnsureState(ctx context.Context, maxDepth, maxPages int) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO crawl_state (id, max_depth, max_pages)
		VALUES (TRUE, $1, $2)
		ON CONFLICT (id) DO NOTHING
	`, maxDepth, maxPages)
	return err
}

// EnqueueSeed schedules the seed when it is neither stored nor already queued
// and the page budget still has room. The inserted row is unpublished.
func (s *Store) EnqueueSeed(ctx context.Context, rawURL string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var scheduled, maxPages int
	err = tx.QueryRow(ctx, `SELECT scheduled, max_pages FROM crawl_state WHERE id FOR UPDATE`).Scan(&scheduled, &maxPages)
	if err != nil {
		return false, err
	}
	if scheduled >= maxPages {
		return false, nil
	}

	var stored bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pages WHERE url = $1)`, rawURL).Scan(&stored); err != nil {
		return false, err
	}
	if stored {
		return false, nil
	}

	var inserted string
	err = tx.QueryRow(ctx, `
		INSERT INTO frontier (url, depth)
		VALUES ($1, 0)
		ON CONFLICT (url) DO NOTHING
		RETURNING url
	`, rawURL).Scan(&inserted)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE crawl_state SET scheduled = scheduled + 1 WHERE id`); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// Depth reports the scheduled depth of a frontier URL.
func (s *Store) Depth(ctx context.Context, rawURL string) (int, bool, error) {
	var depth int
	err := s.pool.QueryRow(ctx, `SELECT depth FROM frontier WHERE url = $1`, rawURL).Scan(&depth)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return depth, true, nil
}

// SaveRaw inserts a downloaded page. A URL that is already present is left unchanged.
// inserted reports whether this call created the row.
func (s *Store) SaveRaw(ctx context.Context, rawURL, html string, status, depth int) (bool, error) {
	var inserted string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO pages (url, html, status, depth)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (url) DO NOTHING
		RETURNING url
	`, rawURL, html, status, depth).Scan(&inserted)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// Load returns the stored page and the shared max depth.
func (s *Store) Load(ctx context.Context, rawURL string) (PageRecord, bool, error) {
	var page PageRecord
	err := s.pool.QueryRow(ctx, `
		SELECT p.html, p.depth, p.parsed_at IS NOT NULL, s.max_depth
		FROM pages p
		CROSS JOIN crawl_state s
		WHERE p.url = $1
	`, rawURL).Scan(&page.HTML, &page.Depth, &page.Parsed, &page.MaxDepth)
	if errors.Is(err, pgx.ErrNoRows) {
		return PageRecord{}, false, nil
	}
	if err != nil {
		return PageRecord{}, false, err
	}
	return page, true, nil
}

// FinishParse marks the page parsed and schedules new links while the shared budget allows.
// Links are ignored once the page depth has reached max depth.
// A page that is already parsed returns no new URLs.
// The returned URLs were inserted into frontier by this call and are not published yet.
func (s *Store) FinishParse(ctx context.Context, rawURL, title string, links []string) ([]string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var depth int
	var parsed bool
	err = tx.QueryRow(ctx, `
		SELECT depth, parsed_at IS NOT NULL
		FROM pages
		WHERE url = $1
		FOR UPDATE
	`, rawURL).Scan(&depth, &parsed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var maxDepth, maxPages, scheduled int
	err = tx.QueryRow(ctx, `
		SELECT max_depth, max_pages, scheduled
		FROM crawl_state
		WHERE id
		FOR UPDATE
	`).Scan(&maxDepth, &maxPages, &scheduled)
	if err != nil {
		return nil, err
	}
	if parsed {
		return nil, tx.Commit(ctx)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE pages
		SET title = $2, parsed_at = CURRENT_TIMESTAMP
		WHERE url = $1
	`, rawURL, nullableTitle(title)); err != nil {
		return nil, err
	}

	var enqueued []string
	if depth < maxDepth {
		for _, link := range links {
			if scheduled >= maxPages {
				break
			}
			var inserted string
			err = tx.QueryRow(ctx, `
				INSERT INTO frontier (url, depth)
				SELECT $1, $2
				WHERE NOT EXISTS (SELECT 1 FROM pages WHERE url = $1)
				ON CONFLICT (url) DO NOTHING
				RETURNING url
			`, link, depth+1).Scan(&inserted)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, err
			}
			scheduled++
			enqueued = append(enqueued, inserted)
		}
		if _, err := tx.Exec(ctx, `UPDATE crawl_state SET scheduled = $1 WHERE id`, scheduled); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return enqueued, nil
}

// Unpublished returns frontier URLs that have not been sent to Kafka yet.
func (s *Store) Unpublished(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT url FROM frontier WHERE NOT published ORDER BY url`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var urls []string
	for rows.Next() {
		var rawURL string
		if err := rows.Scan(&rawURL); err != nil {
			return nil, err
		}
		urls = append(urls, rawURL)
	}
	return urls, rows.Err()
}

// MarkPublished records that rawURL was sent to the fetch topic.
func (s *Store) MarkPublished(ctx context.Context, rawURL string) error {
	_, err := s.pool.Exec(ctx, `UPDATE frontier SET published = TRUE WHERE url = $1`, rawURL)
	return err
}

func nullableTitle(title string) any {
	if title == "" {
		return nil
	}
	return title
}
