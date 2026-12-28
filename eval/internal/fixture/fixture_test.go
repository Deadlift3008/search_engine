package fixture

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestLoadFixtureShape(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller path")
	}
	dir := filepath.Join(filepath.Dir(file), "..", "..", "testdata")
	docs, queries, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	urls := make(map[string]struct{}, len(docs))
	for _, doc := range docs {
		if doc.URL == "" || doc.Title == "" || doc.Body == "" {
			t.Fatalf("incomplete document %+v", doc)
		}
		urls[doc.URL] = struct{}{}
	}
	var searchN, semanticN int
	for _, query := range queries {
		if query.Q == "" || len(query.Relevant) == 0 {
			t.Fatalf("incomplete query %+v", query)
		}
		switch query.Endpoint {
		case "search":
			searchN++
		case "semantic":
			semanticN++
		default:
			t.Fatalf("unknown endpoint %q", query.Endpoint)
		}
		for _, url := range query.Relevant {
			if _, ok := urls[url]; !ok {
				t.Fatalf("query %q refers to missing url %s", query.Q, url)
			}
		}
	}
	if searchN == 0 || semanticN == 0 {
		t.Fatalf("search=%d semantic=%d", searchN, semanticN)
	}
}
