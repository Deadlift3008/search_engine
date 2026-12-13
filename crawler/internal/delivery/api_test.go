package delivery

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"search_engine/crawler/internal/storage/postgres"
)

func TestDeliveryAPI(t *testing.T) {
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
	if _, err := pool.Exec(ctx, `DELETE FROM pages WHERE url LIKE 'https://example.test/delivery/%'`); err != nil {
		t.Fatal(err)
	}
	parkUndelivered(t, pool)

	store := postgres.New(pool)
	server := httptest.NewServer(NewHandler(store, 5))
	t.Cleanup(server.Close)
	prefix := fmt.Sprintf("https://example.test/delivery/%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM pages WHERE url LIKE $1`, prefix+"/%")
	})

	ids := insertPages(t, pool, prefix+"/batch", 4)
	var (
		mu   sync.Mutex
		got  = map[int64]pageJSON{}
		wg   sync.WaitGroup
		errs = make(chan error, 2)
	)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pages, err := postDeliver(server.URL, 2)
			if err != nil {
				errs <- err
				return
			}
			mu.Lock()
			for _, page := range pages {
				got[page.ID] = page
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if len(got) != len(ids) {
		t.Fatalf("delivered %d pages, want %d", len(got), len(ids))
	}
	for _, id := range ids {
		page, ok := got[id]
		if !ok {
			t.Fatalf("missing id %d", id)
		}
		if page.URL == "" || page.HTML == "" || page.Attempt != 1 {
			t.Fatalf("page = %+v", page)
		}
	}

	first := got[ids[0]]
	if err := postRefs(server.URL+"/v1/pages/ack", []pageJSON{first}); err != nil {
		t.Fatal(err)
	}
	again, err := postDeliver(server.URL, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range again {
		if page.ID == first.ID {
			t.Fatalf("acked page %d was delivered again", first.ID)
		}
	}

	staleURL := httptest.NewServer(NewHandler(store, 5))
	t.Cleanup(staleURL.Close)
	staleID := insertPages(t, pool, prefix+"/stale", 1)[0]
	leased, err := postDeliver(staleURL.URL, 10)
	if err != nil {
		t.Fatal(err)
	}
	var stale pageJSON
	for _, page := range leased {
		if page.ID == staleID {
			stale = page
		}
	}
	if stale.ID == 0 {
		t.Fatal("stale page was not delivered")
	}
	if err := postRefs(staleURL.URL+"/v1/pages/fail", []pageJSON{stale}); err != nil {
		t.Fatal(err)
	}
	leased, err = postDeliver(staleURL.URL, 10)
	if err != nil {
		t.Fatal(err)
	}
	var renewed pageJSON
	for _, page := range leased {
		if page.ID == staleID {
			renewed = page
		}
	}
	if renewed.Attempt != stale.Attempt+1 {
		t.Fatalf("attempt = %d, want %d", renewed.Attempt, stale.Attempt+1)
	}
	if err := postRefs(staleURL.URL+"/v1/pages/ack", []pageJSON{stale}); err != nil {
		t.Fatal(err)
	}
	status := deliveryStatus(t, pool, staleID)
	if status != "leased" {
		t.Fatalf("status after stale ack = %s", status)
	}
	if err := postRefs(staleURL.URL+"/v1/pages/ack", []pageJSON{renewed}); err != nil {
		t.Fatal(err)
	}
	if status = deliveryStatus(t, pool, staleID); status != "delivered" {
		t.Fatalf("status = %s", status)
	}

	short := httptest.NewServer(NewHandler(store, 2))
	t.Cleanup(short.Close)
	failID := insertPages(t, pool, prefix+"/fail", 1)[0]
	for range 2 {
		pages, err := postDeliver(short.URL, 10)
		if err != nil {
			t.Fatal(err)
		}
		var page pageJSON
		for _, item := range pages {
			if item.ID == failID {
				page = item
			}
		}
		if page.ID == 0 {
			t.Fatal("fail page was not delivered")
		}
		if err := postRefs(short.URL+"/v1/pages/fail", []pageJSON{page}); err != nil {
			t.Fatal(err)
		}
	}
	if status := deliveryStatus(t, pool, failID); status != "exhausted" {
		t.Fatalf("status = %s", status)
	}
	left, err := postDeliver(short.URL, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range left {
		if page.ID == failID {
			t.Fatal("exhausted page was delivered")
		}
	}

	reapServer := httptest.NewServer(NewHandler(store, 1))
	t.Cleanup(reapServer.Close)
	reapID := insertPages(t, pool, prefix+"/reap", 1)[0]
	pages, err := postDeliver(reapServer.URL, 10)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, page := range pages {
		if page.ID == reapID {
			found = true
		}
	}
	if !found {
		t.Fatal("reap page was not delivered")
	}
	if _, err := pool.Exec(ctx, `
		UPDATE pages SET leased_at = now() - interval '1 hour' WHERE id = $1
	`, reapID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Reap(ctx, time.Minute, 1); err != nil {
		t.Fatal(err)
	}
	if status := deliveryStatus(t, pool, reapID); status != "exhausted" {
		t.Fatalf("reaped status = %s", status)
	}
	left, err = postDeliver(reapServer.URL, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range left {
		if page.ID == reapID {
			t.Fatal("reaped page was delivered")
		}
	}
}

type pageJSON struct {
	ID      int64  `json:"id"`
	URL     string `json:"url"`
	HTML    string `json:"html"`
	Attempt int    `json:"attempt"`
}

func postDeliver(rawURL string, limit int) ([]pageJSON, error) {
	body, err := json.Marshal(map[string]int{"limit": limit})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, rawURL+"/v1/pages/deliver", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("deliver status %d: %s", resp.StatusCode, raw)
	}
	var payload struct {
		Pages []pageJSON `json:"pages"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	return payload.Pages, nil
}

func postRefs(rawURL string, pages []pageJSON) error {
	body, err := json.Marshal(map[string]any{"pages": pages})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("status %d: %s", resp.StatusCode, raw)
	}
	return nil
}

func deliveryStatus(t *testing.T, pool *pgxpool.Pool, id int64) string {
	t.Helper()
	var status string
	err := pool.QueryRow(context.Background(), `SELECT delivery_status FROM pages WHERE id = $1`, id).Scan(&status)
	if err != nil {
		t.Fatal(err)
	}
	return status
}

func insertPages(t *testing.T, pool *pgxpool.Pool, prefix string, n int) []int64 {
	t.Helper()
	ids := make([]int64, 0, n)
	for i := range n {
		var id int64
		err := pool.QueryRow(context.Background(), `
			INSERT INTO pages (url, html, status)
			VALUES ($1, $2, 200)
			RETURNING id
		`, fmt.Sprintf("%s/%d", prefix, i), "<p>body</p>").Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

type parkedRow struct {
	id     int64
	status string
}

func parkUndelivered(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	rows, err := pool.Query(ctx, `
		SELECT id, delivery_status FROM pages
		WHERE delivery_status IN ('pending', 'failed')
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var saved []parkedRow
	for rows.Next() {
		var row parkedRow
		if err := rows.Scan(&row.id, &row.status); err != nil {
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
			UPDATE pages SET delivery_status = 'delivered' WHERE id = ANY($1)
		`, ids); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, row := range saved {
			_, _ = pool.Exec(context.Background(), `
				UPDATE pages SET delivery_status = $2, delivered_at = NULL WHERE id = $1
			`, row.id, row.status)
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
