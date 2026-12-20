package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"search_engine/crawler/internal/storage/postgres"
)

func TestExportRejectsLimit(t *testing.T) {
	server := httptest.NewServer(NewHandler(nil, 5))
	t.Cleanup(server.Close)

	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/pages/export", bytes.NewReader([]byte(`{"limit":0}`)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		if err := resp.Body.Close(); err != nil {
			t.Error(err)
		}
	}()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestExportPages(t *testing.T) {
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

	store := postgres.New(pool)
	server := httptest.NewServer(NewHandler(store, 5))
	t.Cleanup(server.Close)
	prefix := fmt.Sprintf("https://example.test/export/%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM pages WHERE url LIKE $1`, prefix+"/%")
	})
	ids := insertPages(t, pool, prefix+"/page", 3)
	if _, err := pool.Exec(ctx, `UPDATE pages SET delivery_status = 'delivered' WHERE id = $1`, ids[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE pages SET delivery_status = 'leased', leased_at = now() WHERE id = $1
	`, ids[1]); err != nil {
		t.Fatal(err)
	}
	before := []string{
		deliveryStatus(t, pool, ids[0]),
		deliveryStatus(t, pool, ids[1]),
		deliveryStatus(t, pool, ids[2]),
	}
	leasedBefore := leasedAt(t, pool, ids[1])

	afterID := ids[0] - 1
	if afterID < 0 {
		afterID = 0
	}
	first := postExport(t, server.URL, afterID, 2)
	if len(first) == 0 || len(first) > 2 {
		t.Fatalf("first export size = %d", len(first))
	}
	got := exportPrefix(t, server.URL, prefix, afterID)
	if len(got) != 3 || got[0].ID != ids[0] || got[1].ID != ids[1] || got[2].ID != ids[2] {
		t.Fatalf("export pages = %+v", got)
	}
	if got[0].HTML == "" || got[0].URL == "" {
		t.Fatalf("page = %+v", got[0])
	}
	next := postExport(t, server.URL, got[0].ID, 2)
	foundSecond := false
	for _, page := range next {
		if page.ID == got[0].ID {
			t.Fatalf("page %d repeated after after_id", page.ID)
		}
		if page.ID == ids[1] {
			foundSecond = true
		}
	}
	if !foundSecond {
		t.Fatalf("second export = %+v", next)
	}
	for i, id := range ids {
		if deliveryStatus(t, pool, id) != before[i] {
			t.Fatalf("export changed delivery status of %d", id)
		}
	}
	if leasedAt(t, pool, ids[1]) != leasedBefore {
		t.Fatal("export changed the lease")
	}
}

func exportPrefix(t *testing.T, rawURL, prefix string, afterID int64) []pageJSON {
	t.Helper()
	var got []pageJSON
	for {
		batch := postExport(t, rawURL, afterID, 2)
		if len(batch) == 0 {
			return got
		}
		for _, page := range batch {
			afterID = page.ID
			if strings.HasPrefix(page.URL, prefix) {
				got = append(got, page)
			}
		}
		if len(got) == 3 {
			return got
		}
	}
}

func leasedAt(t *testing.T, pool *pgxpool.Pool, id int64) string {
	t.Helper()
	var value *time.Time
	if err := pool.QueryRow(context.Background(), `SELECT leased_at FROM pages WHERE id = $1`, id).Scan(&value); err != nil {
		t.Fatal(err)
	}
	if value == nil {
		return ""
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func postExport(t *testing.T, rawURL string, afterID int64, limit int) []pageJSON {
	t.Helper()
	body, err := json.Marshal(map[string]any{"limit": limit, "after_id": afterID})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, rawURL+"/v1/pages/export", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("export status %d: %s", resp.StatusCode, raw)
	}
	var payload struct {
		Pages []pageJSON `json:"pages"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	return payload.Pages
}
