package indexer_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"search_engine/indexer/internal/elastic"
	"search_engine/indexer/internal/extract"
	"search_engine/indexer/internal/indexer"
	"search_engine/indexer/internal/storage/postgres"
)

func TestIndexPipeline(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is not set")
	}
	esURL := os.Getenv("ELASTICSEARCH_URL")
	if esURL == "" {
		t.Skip("ELASTICSEARCH_URL is not set")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	lockDB(t, pool)
	migrate(t, dsn)
	if _, err := pool.Exec(ctx, `DELETE FROM pages WHERE url LIKE 'https://example.test/indexer/%'`); err != nil {
		t.Fatal(err)
	}
	parkUnindexed(t, pool)

	id := time.Now().UnixNano()
	prefix := fmt.Sprintf("https://example.test/indexer/%d", id)
	firstHTML := `<!DOCTYPE html><html><head><title> Alpha  Title </title>` +
		`<style>p { color: red; }</style></head><body>` +
		`<script>secret()</script><p>Hello</p> <b>world</b></body></html>`
	secondHTML := `<html><head><title>Beta</title></head><body><p>Second page</p></body></html>`
	firstID := insertPage(t, pool, prefix+"/one", firstHTML)
	secondID := insertPage(t, pool, prefix+"/two", secondHTML)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM pages WHERE url LIKE $1`, prefix+"/%")
	})

	indexName := "wiki_pages_it_" + strconv.FormatInt(id, 10)
	client, err := elastic.New(esURL, indexName)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.DeleteIndex(context.Background()); err != nil {
			t.Error(err)
		}
	})

	svc := &indexer.Service{
		Store:        pgStore{db: postgres.New(pool)},
		Index:        esIndex{client: client},
		Workers:      2,
		BatchSize:    1,
		PollInterval: 50 * time.Millisecond,
		Lease:        5 * time.Minute,
	}
	runUntilIndexed(t, svc, pool, firstID, secondID)

	wantTitle, wantBody, err := extract.Document(strings.NewReader(firstHTML))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(wantBody, "secret") || strings.Contains(wantBody, "color") || strings.Contains(wantBody, "<") {
		t.Fatalf("body = %q", wantBody)
	}
	if wantTitle != "Alpha  Title" {
		t.Fatalf("title = %q", wantTitle)
	}
	assertDoc(t, client, firstID, prefix+"/one", wantTitle, wantBody)
	secondTitle, secondBody, err := extract.Document(strings.NewReader(secondHTML))
	if err != nil {
		t.Fatal(err)
	}
	assertDoc(t, client, secondID, prefix+"/two", secondTitle, secondBody)

	var indexedAt time.Time
	if err := pool.QueryRow(ctx, `SELECT indexed_at FROM pages WHERE id = $1`, firstID).Scan(&indexedAt); err != nil {
		t.Fatal(err)
	}

	again, cancelAgain := context.WithTimeout(context.Background(), time.Second)
	defer cancelAgain()
	if err := svc.Run(again); err != nil {
		t.Fatal(err)
	}

	assertDoc(t, client, firstID, prefix+"/one", wantTitle, wantBody)
	assertDoc(t, client, secondID, prefix+"/two", secondTitle, secondBody)
	var indexedAgain time.Time
	if err := pool.QueryRow(ctx, `SELECT indexed_at FROM pages WHERE id = $1`, firstID).Scan(&indexedAgain); err != nil {
		t.Fatal(err)
	}
	if !indexedAgain.Equal(indexedAt) {
		t.Fatalf("indexed_at changed from %s to %s", indexedAt, indexedAgain)
	}
}

func runUntilIndexed(t *testing.T, svc *indexer.Service, pool *pgxpool.Pool, ids ...int64) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- svc.Run(ctx)
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()

	deadline := time.Now().Add(20 * time.Second)
	for {
		ready := true
		for _, id := range ids {
			var indexed *time.Time
			err := pool.QueryRow(context.Background(), `SELECT indexed_at FROM pages WHERE id = $1`, id).Scan(&indexed)
			if err != nil {
				t.Fatal(err)
			}
			if indexed == nil {
				ready = false
				break
			}
		}
		if ready {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for indexed_at")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func assertDoc(t *testing.T, client *elastic.Client, id int64, rawURL, title, body string) {
	t.Helper()
	doc, version, found, err := client.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatalf("document %d was not found", id)
	}
	if doc.ID != id || doc.URL != rawURL || doc.Title != title || doc.Body != body {
		t.Fatalf("doc = %+v", doc)
	}
	if version != 1 {
		t.Fatalf("version = %d", version)
	}
}

func insertPage(t *testing.T, pool *pgxpool.Pool, rawURL, pageHTML string) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(context.Background(), `
		INSERT INTO pages (url, html, status)
		VALUES ($1, $2, 200)
		RETURNING id
	`, rawURL, pageHTML).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type pgStore struct {
	db *postgres.Store
}

func (s pgStore) Claim(ctx context.Context, batch int, lease time.Duration) ([]indexer.Page, error) {
	rows, err := s.db.Claim(ctx, batch, lease)
	if err != nil {
		return nil, err
	}
	pages := make([]indexer.Page, len(rows))
	for i, row := range rows {
		pages[i] = indexer.Page{ID: row.ID, URL: row.URL, HTML: row.HTML}
	}
	return pages, nil
}

func (s pgStore) MarkIndexed(ctx context.Context, ids []int64) error {
	return s.db.MarkIndexed(ctx, ids)
}

func (s pgStore) MarkFailed(ctx context.Context, ids []int64) error {
	return s.db.MarkFailed(ctx, ids)
}

type esIndex struct {
	client *elastic.Client
}

func (e esIndex) EnsureIndex(ctx context.Context) error {
	return e.client.EnsureIndex(ctx)
}

func (e esIndex) Bulk(ctx context.Context, docs []indexer.Document) ([]indexer.BulkResult, error) {
	payload := make([]elastic.Document, len(docs))
	for i, doc := range docs {
		payload[i] = elastic.Document{ID: doc.ID, URL: doc.URL, Title: doc.Title, Body: doc.Body}
	}
	items, err := e.client.Bulk(ctx, payload)
	if err != nil {
		return nil, err
	}
	results := make([]indexer.BulkResult, len(items))
	for i, item := range items {
		results[i] = indexer.BulkResult{ID: item.ID, OK: item.OK, Reason: item.Reason}
	}
	return results, nil
}

type parkedRow struct {
	id      int64
	status  string
	started sql.NullTime
}

func parkUnindexed(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	rows, err := pool.Query(ctx, `
		SELECT id, processing_status, processing_started_at
		FROM pages
		WHERE indexed_at IS NULL
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var saved []parkedRow
	for rows.Next() {
		var row parkedRow
		if err := rows.Scan(&row.id, &row.status, &row.started); err != nil {
			t.Fatal(err)
		}
		saved = append(saved, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(saved) > 0 {
		ids := make([]int64, len(saved))
		for i, row := range saved {
			ids[i] = row.id
		}
		if _, err := pool.Exec(ctx, `UPDATE pages SET processing_status = 'indexed' WHERE id = ANY($1)`, ids); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, row := range saved {
			_, _ = pool.Exec(context.Background(), `
				UPDATE pages
				SET processing_status = $2, processing_started_at = $3, indexed_at = NULL
				WHERE id = $1
			`, row.id, row.status, row.started)
		}
	})
}

func lockDB(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(842137)`); err != nil {
		conn.Release()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(842137)`)
		conn.Release()
	})
}

func migrate(t *testing.T, dsn string) {
	t.Helper()
	goose.SetTableName("indexer_goose_version")
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := goose.RunContext(context.Background(), "up", db, migrationsDir(t)); err != nil {
		t.Fatal(err)
	}
}

func migrationsDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime caller")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "migrations")
}
