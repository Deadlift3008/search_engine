// Package postgres stores crawled pages in PostgreSQL.
package postgres

import (
	"context"
	_ "embed"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schemaSQL string

// Page is one row written to pages.
type Page struct {
	URL    string
	Title  string
	HTML   string
	Status int
}

// Store saves pages through a connection pool.
type Store struct {
	pool *pgxpool.Pool
}

// New returns a store that uses pool.
func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Migrate creates the pages table when it is missing.
func (s *Store) Migrate(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, schemaSQL)
	return err
}

// Exists reports whether rawURL is already stored.
func (s *Store) Exists(ctx context.Context, rawURL string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pages WHERE url = $1)`, rawURL).Scan(&exists)
	return exists, err
}

// Save inserts a page. A URL that is already present is left unchanged.
// An empty title is stored as NULL.
func (s *Store) Save(ctx context.Context, page Page) error {
	var title any
	if page.Title != "" {
		title = page.Title
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO pages (url, title, html, status)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (url) DO NOTHING
	`, page.URL, title, page.HTML, page.Status)
	return err
}
