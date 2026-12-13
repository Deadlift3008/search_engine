package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func TestClaimSkipLocked(t *testing.T) {
	store, pool := openStore(t)
	ctx := context.Background()
	ids := insertPages(t, pool, 4)

	var (
		mu  sync.Mutex
		got = map[int64]int{}
		wg  sync.WaitGroup
	)
	errCh := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pages, err := store.Claim(ctx, 2, time.Minute)
			if err != nil {
				errCh <- err
				return
			}
			mu.Lock()
			for _, page := range pages {
				got[page.ID]++
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	if len(got) != len(ids) {
		t.Fatalf("claimed %d rows, want %d", len(got), len(ids))
	}
	for _, id := range ids {
		if got[id] != 1 {
			t.Fatalf("id %d claimed %d times", id, got[id])
		}
	}
}

func TestClaimFailedAndExpiredLease(t *testing.T) {
	store, pool := openStore(t)
	ctx := context.Background()
	ids := insertPages(t, pool, 4)

	if _, err := pool.Exec(ctx, `
		UPDATE pages SET processing_status = 'failed' WHERE id = $1
	`, ids[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE pages
		SET processing_status = 'processing', processing_started_at = now() - interval '1 hour'
		WHERE id = $1
	`, ids[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE pages
		SET processing_status = 'processing', processing_started_at = now()
		WHERE id = $1
	`, ids[2]); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE pages
		SET processing_status = 'indexed', indexed_at = now()
		WHERE id = $1
	`, ids[3]); err != nil {
		t.Fatal(err)
	}

	pages, err := store.Claim(ctx, 10, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	got := map[int64]bool{}
	for _, page := range pages {
		got[page.ID] = true
	}
	if !got[ids[0]] || !got[ids[1]] {
		t.Fatalf("claimed = %v, want failed %d and expired %d", got, ids[0], ids[1])
	}
	if got[ids[2]] || got[ids[3]] {
		t.Fatalf("claimed a fresh processing or indexed row: %v", got)
	}

	if err := store.MarkFailed(ctx, []int64{ids[0]}); err != nil {
		t.Fatal(err)
	}
	again, err := store.Claim(ctx, 10, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != 1 || again[0].ID != ids[0] {
		t.Fatalf("retry claimed %+v", again)
	}
	if err := store.MarkIndexed(ctx, []int64{ids[0], ids[1]}); err != nil {
		t.Fatal(err)
	}
	left, err := store.Claim(ctx, 10, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range left {
		if page.ID == ids[0] || page.ID == ids[1] {
			t.Fatalf("indexed id %d was claimed again", page.ID)
		}
	}
}

func openStore(t *testing.T) (*Store, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is not set")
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
	return New(pool), pool
}

func insertPages(t *testing.T, pool *pgxpool.Pool, n int) []int64 {
	t.Helper()
	ctx := context.Background()
	prefix := fmt.Sprintf("https://example.test/indexer/%d", time.Now().UnixNano())
	ids := make([]int64, 0, n)
	for i := range n {
		var id int64
		err := pool.QueryRow(ctx, `
			INSERT INTO pages (url, html, status)
			VALUES ($1, $2, 200)
			RETURNING id
		`, fmt.Sprintf("%s/%d", prefix, i), "<p>body</p>").Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM pages WHERE url LIKE $1`, prefix+"/%")
	})
	return ids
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
		if _, err := pool.Exec(ctx, `
			UPDATE pages SET processing_status = 'indexed' WHERE id = ANY($1)
		`, ids); err != nil {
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
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "migrations")
}
