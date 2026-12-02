package postgres

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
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

	store := New(pool)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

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
