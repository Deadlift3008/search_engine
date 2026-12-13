package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"
)

func TestFrontierBudget(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, store := openPipeline(ctx, t, dsn)
	snap := snapshotState(ctx, t, pool)
	t.Cleanup(func() { restoreState(ctx, t, pool, snap) })

	var scheduled int
	if err := pool.QueryRow(ctx, `SELECT scheduled FROM crawl_state WHERE id`).Scan(&scheduled); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE crawl_state SET max_depth = 1, max_pages = $1 WHERE id`, scheduled+2); err != nil {
		t.Fatal(err)
	}

	seed := fmt.Sprintf("https://example.test/pipeline/%d", time.Now().UnixNano())
	stored := seed + "/stored"
	childA := seed + "/a"
	childB := seed + "/b"
	deeper := seed + "/deeper"
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM frontier WHERE url = $1 OR url LIKE $2`, seed, seed+"/%")
		_, _ = pool.Exec(context.Background(), `DELETE FROM pages WHERE url = $1 OR url LIKE $2`, seed, seed+"/%")
	})

	if _, err := store.SaveRaw(ctx, stored, "<p>stored</p>", 200, 0); err != nil {
		t.Fatal(err)
	}
	inserted, err := store.EnqueueSeed(ctx, seed)
	if err != nil || !inserted {
		t.Fatalf("inserted=%v err=%v", inserted, err)
	}
	again, err := store.EnqueueSeed(ctx, seed)
	if err != nil || again {
		t.Fatalf("second seed inserted=%v err=%v", again, err)
	}
	saved, err := store.SaveRaw(ctx, seed, "<p>seed</p>", 200, 0)
	if err != nil || !saved {
		t.Fatalf("saved=%v err=%v", saved, err)
	}
	savedAgain, err := store.SaveRaw(ctx, seed, "<p>other</p>", 201, 4)
	if err != nil || savedAgain {
		t.Fatalf("second save saved=%v err=%v", savedAgain, err)
	}

	enqueued, err := store.FinishParse(ctx, seed, "Seed", []string{stored, childA, childA, childB})
	if err != nil {
		t.Fatal(err)
	}
	if len(enqueued) != 1 || enqueued[0] != childA {
		t.Fatalf("enqueued = %v", enqueued)
	}
	var depth int
	if err := pool.QueryRow(ctx, `SELECT depth FROM frontier WHERE url = $1`, childA).Scan(&depth); err != nil {
		t.Fatal(err)
	}
	if depth != 1 {
		t.Fatalf("child depth = %d", depth)
	}

	if _, err := store.SaveRaw(ctx, childA, "<p>child</p>", 200, 1); err != nil {
		t.Fatal(err)
	}
	more, err := store.FinishParse(ctx, childA, "Child", []string{deeper})
	if err != nil {
		t.Fatal(err)
	}
	if len(more) != 0 {
		t.Fatalf("links beyond max depth = %v", more)
	}

	repeated, err := store.FinishParse(ctx, seed, "Other", []string{seed + "/z"})
	if err != nil {
		t.Fatal(err)
	}
	if len(repeated) != 0 {
		t.Fatalf("reparse enqueued %v", repeated)
	}
	var title string
	if err := pool.QueryRow(ctx, `SELECT title FROM pages WHERE url = $1`, seed).Scan(&title); err != nil {
		t.Fatal(err)
	}
	if title != "Seed" {
		t.Fatalf("title = %q", title)
	}

	pending, err := store.Unpublished(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !containsURL(pending, seed) || !containsURL(pending, childA) {
		t.Fatalf("unpublished = %v", pending)
	}
	if err := store.MarkPublished(ctx, seed); err != nil {
		t.Fatal(err)
	}
	pending, err = store.Unpublished(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if containsURL(pending, seed) || !containsURL(pending, childA) {
		t.Fatalf("unpublished after mark = %v", pending)
	}
}

func containsURL(urls []string, rawURL string) bool {
	for _, candidate := range urls {
		if candidate == rawURL {
			return true
		}
	}
	return false
}

type stateSnap struct {
	exists    bool
	maxDepth  int
	maxPages  int
	scheduled int
}

func openPipeline(ctx context.Context, t *testing.T, dsn string) (*pgxpool.Pool, *Store) {
	t.Helper()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := goose.Up(sqlDB, migrationsDir(t)); err != nil {
		t.Fatal(err)
	}
	store := New(pool)
	if err := store.EnsureState(ctx, 2, 100); err != nil {
		t.Fatal(err)
	}
	return pool, store
}

func snapshotState(ctx context.Context, t *testing.T, pool *pgxpool.Pool) stateSnap {
	t.Helper()
	var snap stateSnap
	err := pool.QueryRow(ctx, `SELECT max_depth, max_pages, scheduled FROM crawl_state WHERE id`).Scan(&snap.maxDepth, &snap.maxPages, &snap.scheduled)
	if err != nil {
		t.Fatal(err)
	}
	snap.exists = true
	return snap
}

func restoreState(ctx context.Context, t *testing.T, pool *pgxpool.Pool, snap stateSnap) {
	t.Helper()
	if !snap.exists {
		if _, err := pool.Exec(ctx, `DELETE FROM crawl_state`); err != nil {
			t.Error(err)
		}
		return
	}
	_, err := pool.Exec(ctx, `UPDATE crawl_state SET max_depth = $1, max_pages = $2, scheduled = $3 WHERE id`, snap.maxDepth, snap.maxPages, snap.scheduled)
	if err != nil {
		t.Error(err)
	}
}
