package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func TestStoreRoundTrip(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is not set")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := sqlDB.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := goose.Up(sqlDB, migrationsDir(t)); err != nil {
		t.Fatal(err)
	}

	store := New(pool)

	fresh := fmt.Sprintf("https://example.test/pages/%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM pages WHERE url = $1 OR url = $2`, fresh, fresh+"/empty")
	})

	exists, err := store.Exists(ctx, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("new url already exists")
	}
	if err := store.Save(ctx, Page{URL: fresh, Title: "First", HTML: "<p>one</p>", Status: 200}); err != nil {
		t.Fatal(err)
	}
	exists, err = store.Exists(ctx, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("saved url was not found")
	}
	if err := store.Save(ctx, Page{URL: fresh, Title: "Second", HTML: "<p>two</p>", Status: 201}); err != nil {
		t.Fatal(err)
	}

	var title, html string
	var status int
	err = pool.QueryRow(ctx, `SELECT title, html, status FROM pages WHERE url = $1`, fresh).Scan(&title, &html, &status)
	if err != nil {
		t.Fatal(err)
	}
	if title != "First" || html != "<p>one</p>" || status != 200 {
		t.Fatalf("row = %q %q %d", title, html, status)
	}

	empty := fresh + "/empty"
	if err := store.Save(ctx, Page{URL: empty, HTML: "<p></p>", Status: 200}); err != nil {
		t.Fatal(err)
	}
	var storedTitle *string
	err = pool.QueryRow(ctx, `SELECT title FROM pages WHERE url = $1`, empty).Scan(&storedTitle)
	if err != nil {
		t.Fatal(err)
	}
	if storedTitle != nil {
		t.Fatalf("title = %q, want NULL", *storedTitle)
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
