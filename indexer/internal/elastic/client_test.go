package elastic

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBulkBodyAndPartialResponse(t *testing.T) {
	docs := []Document{
		{ID: 7, URL: "https://example.test/a", Title: "T", Body: "a & b"},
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

func TestEnsureIndexTwice(t *testing.T) {
	var puts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodHead:
			if puts == 0 {
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(http.StatusOK)
		case http.MethodPut:
			puts++
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"acknowledged":true}`)
		default:
			http.Error(w, "unexpected", http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(server.Close)

	client, err := New(server.URL, "wiki_pages")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := client.EnsureIndex(ctx); err != nil {
		t.Fatal(err)
	}
	if err := client.EnsureIndex(ctx); err != nil {
		t.Fatal(err)
	}
	if puts != 1 {
		t.Fatalf("puts = %d", puts)
	}
}

func TestEnsureIndexAlreadyExists(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"type":"resource_already_exists_exception","reason":"exists"}}`)
	}))
	t.Cleanup(server.Close)

	client, err := New(server.URL, "wiki_pages")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.EnsureIndex(context.Background()); err != nil {
		t.Fatal(err)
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
				"_source": {"id": 7, "url": "https://example.test/a", "title": "T", "body": "hello"}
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
	if !found || version != 1 || doc.ID != 7 || doc.Title != "T" || doc.Body != "hello" {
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
