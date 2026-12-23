package indexer_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"search_engine/indexer/internal/crawlerapi"
	"search_engine/indexer/internal/elastic"
	"search_engine/indexer/internal/embedding"
	"search_engine/indexer/internal/extract"
	"search_engine/indexer/internal/indexer"
	"search_engine/indexer/internal/schema"
)

func TestIndexPipeline(t *testing.T) {
	esURL := os.Getenv("ELASTICSEARCH_URL")
	embedAddr := os.Getenv("EMBEDDING_ADDR")
	if esURL == "" || embedAddr == "" {
		t.Skip("ELASTICSEARCH_URL and EMBEDDING_ADDR are required")
	}

	const firstHTML = `<!DOCTYPE html><html><head><title> Alpha  Title </title>` +
		`<style>p { color: red; }</style></head><body>` +
		`<script>secret()</script><div id="mw-navigation">Menu</div>` +
		`<div id="mw-content-text"><h1>Hello heading</h1><p>Hello</p> <b>world</b></div>` +
		`</body></html>`
	const secondHTML = `<html><head><title>Beta</title></head><body><p>Second page</p></body></html>`

	var mu sync.Mutex
	var acks []crawlerapi.Ref
	pending := []crawlerapi.Page{
		{ID: 1, URL: "https://example.test/indexer/one", HTML: firstHTML, Attempt: 1},
		{ID: 2, URL: "https://example.test/indexer/two", HTML: secondHTML, Attempt: 1},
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
		case "/v1/pages/deliver":
			mu.Lock()
			pages := pending
			pending = nil
			mu.Unlock()
			if pages == nil {
				pages = []crawlerapi.Page{}
			}
			writeJSON(w, map[string]any{"pages": pages})
		case "/v1/pages/ack":
			var payload struct {
				Pages []crawlerapi.Ref `json:"pages"`
			}
			if err := json.Unmarshal(body, &payload); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			acks = append(acks, payload.Pages...)
			mu.Unlock()
			writeJSON(w, map[string]bool{"ok": true})
		case "/v1/pages/fail":
			writeJSON(w, map[string]bool{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	id := time.Now().UnixNano()
	indexName := "wiki_pages_it_" + strconv.FormatInt(id, 10)
	search, err := elastic.New(esURL, indexName)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := search.DeleteIndex(context.Background()); err != nil {
			t.Error(err)
		}
	})
	api, err := crawlerapi.New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	embedder, err := embedding.New(embedAddr, schema.DefaultEmbeddingDims)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := embedder.Close(); err != nil {
			t.Error(err)
		}
	})
	svc := &indexer.Service{
		Source:        apiSource{client: api},
		Index:         esIndex{client: search},
		Embedder:      embedder,
		EmbeddingDims: schema.DefaultEmbeddingDims,
		Workers:       1,
		BatchSize:     10,
		BackoffBase:   20 * time.Millisecond,
		BackoffMax:    50 * time.Millisecond,
		Rand:          func(int64) int64 { return 0 },
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- svc.Run(ctx)
	}()
	deadline := time.Now().Add(60 * time.Second)
	for {
		mu.Lock()
		n := len(acks)
		mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for ack")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	first, err := extract.Document(strings.NewReader(firstHTML))
	if err != nil {
		t.Fatal(err)
	}
	if first.Title != "Alpha  Title" || strings.Contains(first.Body, "secret") || strings.Contains(first.Body, "color") {
		t.Fatalf("title=%q body=%q", first.Title, first.Body)
	}
	if len(first.H1) != 1 || first.H1[0] != "Hello heading" || first.Nav != "Menu" {
		t.Fatalf("first = %+v", first)
	}
	target, found, err := search.AliasTarget(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !found || target != schema.PhysicalIndex(indexName) {
		t.Fatalf("alias target = %q found=%v", target, found)
	}
	assertDoc(t, search, 1, "https://example.test/indexer/one", first)
	firstVector := assertEmbedding(t, search, 1)
	second, err := extract.Document(strings.NewReader(secondHTML))
	if err != nil {
		t.Fatal(err)
	}
	assertDoc(t, search, 2, "https://example.test/indexer/two", second)
	secondVector := assertEmbedding(t, search, 2)
	if vectorsEqual(firstVector, secondVector) {
		t.Fatal("different pages produced the same embedding")
	}

	again, cancelAgain := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancelAgain()
	if err := svc.Run(again); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(acks) != 2 {
		t.Fatalf("acks = %d after the second run", len(acks))
	}
	mu.Unlock()
	assertDoc(t, search, 1, "https://example.test/indexer/one", first)
}

func assertDoc(t *testing.T, client *elastic.Client, id int64, rawURL string, want schema.Document) {
	t.Helper()
	doc, version, found, err := client.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatalf("document %d was not found", id)
	}
	if doc.ID != id || doc.URL != rawURL || doc.Title != want.Title || doc.Body != want.Body || version != 1 {
		t.Fatalf("doc = %+v version=%d", doc, version)
	}
	if len(doc.H1) != len(want.H1) || doc.Nav != want.Nav || doc.Service != want.Service {
		t.Fatalf("doc fields = %+v want %+v", doc, want)
	}
	if len(want.H1) > 0 && doc.H1[0] != want.H1[0] {
		t.Fatalf("h1 = %#v", doc.H1)
	}
}

func assertEmbedding(t *testing.T, client *elastic.Client, id int64) []float32 {
	t.Helper()
	doc, _, found, err := client.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatalf("document %d was not found", id)
	}
	if len(doc.Embedding) != schema.DefaultEmbeddingDims {
		t.Fatalf("embedding dims = %d", len(doc.Embedding))
	}
	return doc.Embedding
}

func vectorsEqual(left, right []float32) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

type fakeEmbedder struct{}

func (fakeEmbedder) Embed(context.Context, string) ([]float32, error) {
	vector := make([]float32, schema.DefaultEmbeddingDims)
	vector[0] = 1
	return vector, nil
}

func writeJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(body); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

type apiSource struct {
	client *crawlerapi.Client
}

func (s apiSource) Deliver(ctx context.Context, limit int) ([]indexer.Page, error) {
	rows, err := s.client.Deliver(ctx, limit)
	if err != nil {
		return nil, err
	}
	pages := make([]indexer.Page, len(rows))
	for i, row := range rows {
		pages[i] = indexer.Page{ID: row.ID, URL: row.URL, HTML: row.HTML, Attempt: row.Attempt}
	}
	return pages, nil
}

func (s apiSource) Ack(ctx context.Context, pages []indexer.Ack) error {
	return s.client.Ack(ctx, refs(pages))
}

func (s apiSource) Fail(ctx context.Context, pages []indexer.Ack) error {
	return s.client.Fail(ctx, refs(pages))
}

func refs(pages []indexer.Ack) []crawlerapi.Ref {
	out := make([]crawlerapi.Ref, len(pages))
	for i, page := range pages {
		out[i] = crawlerapi.Ref{ID: page.ID, Attempt: page.Attempt}
	}
	return out
}

type esIndex struct {
	client *elastic.Client
}

func (e esIndex) EnsureIndex(ctx context.Context) error {
	return e.client.EnsureIndex(ctx)
}

func (e esIndex) CreateVersion(ctx context.Context, version int) error {
	return e.client.CreateVersion(ctx, version)
}

func (e esIndex) Bulk(ctx context.Context, docs []indexer.Document) ([]indexer.BulkResult, error) {
	return bulkItems(e.client.Bulk(ctx, docs))
}

func (e esIndex) BulkVersion(ctx context.Context, version int, docs []indexer.Document) ([]indexer.BulkResult, error) {
	return bulkItems(e.client.BulkVersion(ctx, version, docs))
}

func (e esIndex) RefreshVersion(ctx context.Context, version int) error {
	return e.client.RefreshVersion(ctx, version)
}

func bulkItems(items []elastic.Item, err error) ([]indexer.BulkResult, error) {
	if err != nil {
		return nil, err
	}
	results := make([]indexer.BulkResult, len(items))
	for i, item := range items {
		results[i] = indexer.BulkResult{ID: item.ID, OK: item.OK, Reason: item.Reason}
	}
	return results, nil
}
