package elastic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"search_engine/indexer/internal/schema"
)

func TestBulkBodyAndPartialResponse(t *testing.T) {
	docs := []Document{
		{ID: 7, URL: "https://example.test/a", Title: "T", Body: "a & b", H1: []string{"Head"}},
		{ID: 8, URL: "https://example.test/b", Title: "U", Body: "second"},
	}
	raw, err := bulkBody("wiki_pages", docs)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, `"_index":"wiki_pages"`) || !strings.Contains(text, `"_id":"7"`) {
		t.Fatalf("bulk body = %s", text)
	}
	if !strings.Contains(text, `"body":"a & b"`) {
		t.Fatalf("bulk body escaped &: %s", text)
	}
	if strings.Count(text, "\n") != 4 {
		t.Fatalf("bulk lines = %d\n%s", strings.Count(text, "\n"), text)
	}

	response := `{
		"errors": true,
		"items": [
			{"index": {"_id": "7", "status": 201}},
			{"index": {"_id": "8", "status": 400, "error": {"type": "mapper_parsing_exception", "reason": "bad"}}}
		]
	}`
	items, err := parseBulk(response, docs)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || !items[0].OK || items[0].ID != 7 {
		t.Fatalf("first item = %+v", items[0])
	}
	if items[1].OK || items[1].ID != 8 || !strings.Contains(items[1].Reason, "bad") {
		t.Fatalf("second item = %+v", items[1])
	}
}

func TestGetRoundTrip(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/wiki_pages/_doc/7" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"_id": "7",
				"_version": 1,
				"found": true,
				"_source": {"id": 7, "url": "https://example.test/a", "title": "T", "body": "hello", "h1": ["Head"]}
			}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)

	client, err := New(server.URL, "wiki_pages")
	if err != nil {
		t.Fatal(err)
	}
	doc, version, found, err := client.Get(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if !found || version != 1 || doc.ID != 7 || doc.Title != "T" || doc.Body != "hello" || len(doc.H1) != 1 {
		t.Fatalf("doc = %+v version=%d found=%v", doc, version, found)
	}
	_, _, found, err = client.Get(context.Background(), 9)
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatal("missing document was found")
	}
}

func TestWaitReadyAcceptsYellow(t *testing.T) {
	var sawRefresh, sawHealth bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/wiki_pages_v1/_refresh":
			sawRefresh = true
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"_shards":{"failed":0}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/_cluster/health/wiki_pages_v1":
			sawHealth = true
			if r.URL.Query().Get("wait_for_status") != "yellow" {
				t.Errorf("wait_for_status = %q", r.URL.Query().Get("wait_for_status"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"status":"yellow","timed_out":false}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	client, err := New(server.URL, "wiki_pages")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.WaitReady(context.Background(), "wiki_pages_v1"); err != nil {
		t.Fatal(err)
	}
	if !sawRefresh || !sawHealth {
		t.Fatalf("refresh=%v health=%v", sawRefresh, sawHealth)
	}
}

func TestWaitReadyRejectsRed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/wiki_pages_v1/_refresh":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/_cluster/health/wiki_pages_v1":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"status":"red","timed_out":false}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	client, err := New(server.URL, "wiki_pages")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.WaitReady(context.Background(), "wiki_pages_v1"); err == nil {
		t.Fatal("expected health error")
	}
}

func TestSwitchRejectsUnreadyIndex(t *testing.T) {
	var aliasPosted bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodHead && r.URL.Path == "/wiki_pages_v2":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/wiki_pages_v2":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"wiki_pages_v2":{"mappings":{"_meta":{"schema_version":2,"embedding_model":"all-MiniLM-L6-v2","embedding_dims":384}}}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/wiki_pages_v2/_refresh":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/_cluster/health/wiki_pages_v2":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"status":"red","timed_out":true}`)
		case r.Method == http.MethodPost && r.URL.Path == "/_aliases":
			aliasPosted = true
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	client, err := New(server.URL, "wiki_pages")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Switch(context.Background(), 2); err == nil {
		t.Fatal("expected unready error")
	}
	if aliasPosted {
		t.Fatal("alias moved to an unready index")
	}
}

func TestEnsureIndexCreatesAlias(t *testing.T) {
	client := liveClient(t)
	ctx := context.Background()
	if err := client.EnsureIndex(ctx); err != nil {
		t.Fatal(err)
	}
	if err := client.EnsureIndex(ctx); err != nil {
		t.Fatal(err)
	}
	target, found, err := client.AliasTarget(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !found || target != schema.PhysicalIndex(client.index) {
		t.Fatalf("alias target = %q found=%v", target, found)
	}
	status, _, err := client.do(ctx, http.MethodHead, client.endpoint("/"+schema.PhysicalIndexVersion(client.index, 2)), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusNotFound {
		t.Fatalf("second physical index status = %d", status)
	}
	if err := client.ReadyAlias(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureIndexRejectsOtherVersion(t *testing.T) {
	client := liveClient(t)
	ctx := context.Background()
	if err := client.CreateVersion(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if err := client.Switch(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if err := client.EnsureIndex(ctx); err == nil {
		t.Fatal("expected version error")
	}
	target, found, err := client.AliasTarget(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !found || target != schema.PhysicalIndexVersion(client.index, 2) {
		t.Fatalf("alias moved to %q", target)
	}
}

func TestEnsureIndexRejectsOtherEmbeddingDims(t *testing.T) {
	client := liveClient(t)
	ctx := context.Background()
	if err := client.EnsureIndex(ctx); err != nil {
		t.Fatal(err)
	}
	other, err := client.WithEmbedding(schema.DefaultEmbeddingModel, 768)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.EnsureIndex(ctx); err == nil {
		t.Fatal("expected embedding dims error")
	}
	target, found, err := client.AliasTarget(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !found || target != schema.PhysicalIndex(client.index) {
		t.Fatalf("alias moved to %q", target)
	}
}

func TestEnsureIndexRejectsConcreteIndex(t *testing.T) {
	client := liveClient(t)
	ctx := context.Background()
	payload, err := json.Marshal(schema.CreateIndexBody("", schema.Version, schema.DefaultEmbeddingModel, schema.DefaultEmbeddingDims))
	if err != nil {
		t.Fatal(err)
	}
	status, raw, err := client.do(ctx, http.MethodPut, client.endpoint("/"+client.index), payload, "application/json")
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusOK && status != http.StatusCreated {
		t.Fatalf("create concrete index: %d %s", status, raw)
	}
	if err := client.EnsureIndex(ctx); err == nil {
		t.Fatal("expected concrete index error")
	}
}

func TestAliasDocumentRoundTrip(t *testing.T) {
	client := liveClient(t)
	ctx := context.Background()
	if err := client.EnsureIndex(ctx); err != nil {
		t.Fatal(err)
	}
	doc := Document{
		ID:    7,
		URL:   "https://example.test/a",
		Title: "T",
		H1:    []string{"Head"},
		Body:  "hello",
	}
	items, err := client.Bulk(ctx, []Document{doc})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || !items[0].OK {
		t.Fatalf("bulk = %+v", items)
	}
	got, _, found, err := client.Get(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if !found || got.Title != "T" || got.Body != "hello" || len(got.H1) != 1 || got.H1[0] != "Head" {
		t.Fatalf("doc = %+v", got)
	}
}

func liveClient(t *testing.T) *Client {
	t.Helper()
	esURL := os.Getenv("ELASTICSEARCH_URL")
	if esURL == "" {
		t.Skip("ELASTICSEARCH_URL is not set")
	}
	name := "wiki_pages_it_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	client, err := New(esURL, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_ = client.DeleteVersion(ctx, 1)
		_ = client.DeleteVersion(ctx, 2)
		_ = client.DeleteIndex(ctx)
	})
	return client
}
