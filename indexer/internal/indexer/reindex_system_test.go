package indexer_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"search_engine/indexer/internal/crawlerapi"
	"search_engine/indexer/internal/elastic"
	"search_engine/indexer/internal/indexer"
	"search_engine/indexer/internal/schema"
)

func TestReindexAndSwitch(t *testing.T) {
	esURL := os.Getenv("ELASTICSEARCH_URL")
	if esURL == "" {
		t.Skip("ELASTICSEARCH_URL is not set")
	}

	var mu sync.Mutex
	acks := 0
	fails := 0
	pages := []crawlerapi.Page{
		{ID: 11, URL: "https://example.test/reindex/one", HTML: "<title>New</title><h1>Head</h1><p>fresh</p>"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := r.Body.Close(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/v1/pages/export":
			var req struct {
				Limit   int   `json:"limit"`
				AfterID int64 `json:"after_id"`
			}
			if err := json.Unmarshal(body, &req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			out := make([]crawlerapi.Page, 0)
			for _, page := range pages {
				if page.ID > req.AfterID {
					out = append(out, page)
				}
				if len(out) == req.Limit {
					break
				}
			}
			writeJSON(w, map[string]any{"pages": out})
		case "/v1/pages/ack":
			mu.Lock()
			acks++
			mu.Unlock()
			writeJSON(w, map[string]bool{"ok": true})
		case "/v1/pages/fail":
			mu.Lock()
			fails++
			mu.Unlock()
			writeJSON(w, map[string]bool{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	indexName := "wiki_pages_it_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	search, err := elastic.New(esURL, indexName)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_ = search.DeleteVersion(ctx, 1)
		_ = search.DeleteVersion(ctx, 2)
		if err := search.DeleteIndex(ctx); err != nil {
			t.Error(err)
		}
	})
	ctx := context.Background()
	if err := search.EnsureIndex(ctx); err != nil {
		t.Fatal(err)
	}
	old := elastic.Document{ID: 11, URL: "https://example.test/reindex/one", Title: "Old", Body: "stale"}
	items, err := search.Bulk(ctx, []elastic.Document{old})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || !items[0].OK {
		t.Fatalf("seed bulk = %+v", items)
	}

	api, err := crawlerapi.New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := indexer.Reindex(ctx, apiExport{client: api}, esIndex{client: search}, fakeEmbedder{}, schema.DefaultEmbeddingDims, 2, 10); err != nil {
		t.Fatal(err)
	}
	if err := search.WaitReady(ctx, schema.PhysicalIndexVersion(indexName, 2)); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if acks != 0 || fails != 0 {
		t.Fatalf("reindex called ack=%d fail=%d", acks, fails)
	}
	mu.Unlock()

	target, found, err := search.AliasTarget(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !found || target != schema.PhysicalIndexVersion(indexName, 1) {
		t.Fatalf("alias after reindex = %q", target)
	}
	aliasDoc, _, found, err := search.Get(ctx, 11)
	if err != nil {
		t.Fatal(err)
	}
	if !found || aliasDoc.Body != "stale" {
		t.Fatalf("alias doc = %+v", aliasDoc)
	}
	v2, _, found, err := search.WithIndex(schema.PhysicalIndexVersion(indexName, 2)).Get(ctx, 11)
	if err != nil {
		t.Fatal(err)
	}
	if !found || v2.Title != "New" || len(v2.H1) != 1 || v2.H1[0] != "Head" {
		t.Fatalf("v2 doc = %+v", v2)
	}
	if len(v2.Embedding) != schema.DefaultEmbeddingDims {
		t.Fatalf("v2 embedding dims = %d", len(v2.Embedding))
	}

	if err := search.Switch(ctx, 2); err != nil {
		t.Fatal(err)
	}
	switched, _, found, err := search.Get(ctx, 11)
	if err != nil {
		t.Fatal(err)
	}
	if !found || switched.Title != "New" {
		t.Fatalf("switched doc = %+v", switched)
	}
	if err := search.Switch(ctx, 1); err != nil {
		t.Fatal(err)
	}
	back, _, found, err := search.Get(ctx, 11)
	if err != nil {
		t.Fatal(err)
	}
	if !found || back.Body != "stale" {
		t.Fatalf("rolled back doc = %+v", back)
	}
	if err := search.Switch(ctx, 9); err == nil {
		t.Fatal("expected missing version error")
	}
	target, found, err = search.AliasTarget(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !found || target != schema.PhysicalIndexVersion(indexName, 1) {
		t.Fatalf("alias after missing switch = %q", target)
	}

	if err := search.Switch(ctx, 2); err != nil {
		t.Fatal(err)
	}
	live := elastic.Document{ID: 12, URL: "https://example.test/reindex/two", Title: "Live", Body: "after switch"}
	items, err = search.Bulk(ctx, []elastic.Document{live})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || !items[0].OK {
		t.Fatalf("live bulk = %+v", items)
	}
	got, _, found, err := search.Get(ctx, 12)
	if err != nil {
		t.Fatal(err)
	}
	if !found || got.Title != "Live" {
		t.Fatalf("alias live doc = %+v", got)
	}
	_, _, found, err = search.WithIndex(schema.PhysicalIndexVersion(indexName, 2)).Get(ctx, 12)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("live write missed the current alias version")
	}
	_, _, found, err = search.WithIndex(schema.PhysicalIndexVersion(indexName, 1)).Get(ctx, 12)
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatal("live write landed in the previous version")
	}

	if err := search.Switch(ctx, 1); err != nil {
		t.Fatal(err)
	}
	pending := []crawlerapi.Page{
		{ID: 13, URL: "https://example.test/reindex/three", HTML: "<title>Indexer</title><p>current alias</p>", Attempt: 1},
	}
	liveAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := r.Body.Close(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/v1/pages/deliver":
			mu.Lock()
			out := pending
			pending = nil
			mu.Unlock()
			if out == nil {
				out = []crawlerapi.Page{}
			}
			writeJSON(w, map[string]any{"pages": out})
		case "/v1/pages/ack", "/v1/pages/fail":
			writeJSON(w, map[string]bool{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(liveAPI.Close)
	apiClient, err := crawlerapi.New(liveAPI.URL)
	if err != nil {
		t.Fatal(err)
	}
	svc := &indexer.Service{
		Source:        apiSource{client: apiClient},
		Index:         esIndex{client: search},
		Embedder:      fakeEmbedder{},
		EmbeddingDims: schema.DefaultEmbeddingDims,
		Workers:       1,
		BatchSize:     10,
		BackoffBase:   20 * time.Millisecond,
		BackoffMax:    50 * time.Millisecond,
		Rand:          func(int64) int64 { return 0 },
	}
	runCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- svc.Run(runCtx)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		doc, _, found, err := search.Get(ctx, 13)
		if err != nil {
			t.Fatal(err)
		}
		if found && doc.Title == "Indexer" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the indexer document")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestReindexBulkFailureKeepsAlias(t *testing.T) {
	esURL := os.Getenv("ELASTICSEARCH_URL")
	if esURL == "" {
		t.Skip("ELASTICSEARCH_URL is not set")
	}
	indexName := "wiki_pages_it_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	search, err := elastic.New(esURL, indexName)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_ = search.DeleteVersion(ctx, 1)
		_ = search.DeleteVersion(ctx, 2)
		if err := search.DeleteIndex(ctx); err != nil {
			t.Error(err)
		}
	})
	ctx := context.Background()
	if err := search.EnsureIndex(ctx); err != nil {
		t.Fatal(err)
	}
	source := exportOnce{pages: []indexer.Page{{ID: 1, URL: "https://example.test/a", HTML: "<p>one</p>"}}}
	index := failingVersion{client: search}
	if err := indexer.Reindex(ctx, source, index, fakeEmbedder{}, schema.DefaultEmbeddingDims, 2, 10); err == nil {
		t.Fatal("expected bulk error")
	}
	target, found, err := search.AliasTarget(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !found || target != schema.PhysicalIndexVersion(indexName, 1) {
		t.Fatalf("alias = %q", target)
	}
}

type apiExport struct {
	client *crawlerapi.Client
}

func (s apiExport) Export(ctx context.Context, afterID int64, limit int) ([]indexer.Page, error) {
	rows, err := s.client.Export(ctx, afterID, limit)
	if err != nil {
		return nil, err
	}
	pages := make([]indexer.Page, len(rows))
	for i, row := range rows {
		pages[i] = indexer.Page{ID: row.ID, URL: row.URL, HTML: row.HTML}
	}
	return pages, nil
}

type exportOnce struct {
	pages []indexer.Page
}

func (e exportOnce) Export(_ context.Context, afterID int64, limit int) ([]indexer.Page, error) {
	var out []indexer.Page
	for _, page := range e.pages {
		if page.ID > afterID {
			out = append(out, page)
		}
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

type failingVersion struct {
	client *elastic.Client
}

func (f failingVersion) CreateVersion(ctx context.Context, version int) error {
	return f.client.CreateVersion(ctx, version)
}

func (f failingVersion) BulkVersion(context.Context, int, []indexer.Document) ([]indexer.BulkResult, error) {
	return []indexer.BulkResult{{ID: 1, Reason: "bad"}}, nil
}

func (f failingVersion) RefreshVersion(ctx context.Context, version int) error {
	return f.client.RefreshVersion(ctx, version)
}
