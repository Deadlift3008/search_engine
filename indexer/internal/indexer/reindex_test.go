package indexer

import (
	"context"
	"testing"

	"search_engine/indexer/internal/schema"
)

func TestReindexWritesExportPages(t *testing.T) {
	source := &fakeExport{
		pages: []Page{
			{ID: 1, URL: "https://example.test/a", HTML: "<title>Alpha</title><h1>Head</h1><p>one</p>"},
			{ID: 2, URL: "https://example.test/b", HTML: "<title>Beta</title><p>two</p>"},
		},
	}
	index := &fakeVersionIndex{}
	if err := Reindex(context.Background(), source, index, fakeEmbedder{}, schema.DefaultEmbeddingDims, 2, 10); err != nil {
		t.Fatal(err)
	}
	if index.version != 2 || len(index.docs) != 2 {
		t.Fatalf("index = %+v", index)
	}
	if index.docs[0].Title != "Alpha" || len(index.docs[0].H1) != 1 || index.docs[0].H1[0] != "Head" {
		t.Fatalf("doc = %+v", index.docs[0])
	}
	if len(index.docs[0].Embedding) != schema.DefaultEmbeddingDims {
		t.Fatalf("embedding dims = %d", len(index.docs[0].Embedding))
	}
	if source.acks != 0 || source.fails != 0 {
		t.Fatalf("export touched delivery: ack=%d fail=%d", source.acks, source.fails)
	}
	if index.refreshed != 2 {
		t.Fatalf("refresh version = %d", index.refreshed)
	}
}

func TestReindexStopsOnBulkFailure(t *testing.T) {
	source := &fakeExport{
		pages: []Page{{ID: 1, URL: "https://example.test/a", HTML: "<p>one</p>"}},
	}
	index := &fakeVersionIndex{fail: true}
	if err := Reindex(context.Background(), source, index, fakeEmbedder{}, schema.DefaultEmbeddingDims, 2, 10); err == nil {
		t.Fatal("expected bulk error")
	}
	if index.refreshed != 0 {
		t.Fatalf("refresh after bulk failure = %d", index.refreshed)
	}
}

type fakeExport struct {
	pages []Page
	acks  int
	fails int
}

func (f *fakeExport) Export(_ context.Context, afterID int64, limit int) ([]Page, error) {
	var out []Page
	for _, page := range f.pages {
		if page.ID > afterID {
			out = append(out, page)
		}
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

type fakeVersionIndex struct {
	version   int
	docs      []Document
	fail      bool
	refreshed int
}

func (f *fakeVersionIndex) CreateVersion(_ context.Context, version int) error {
	f.version = version
	return nil
}

func (f *fakeVersionIndex) BulkVersion(_ context.Context, version int, docs []Document) ([]BulkResult, error) {
	f.version = version
	f.docs = append(f.docs, docs...)
	out := make([]BulkResult, len(docs))
	for i, doc := range docs {
		out[i] = BulkResult{ID: doc.ID, OK: !f.fail, Reason: "bad"}
	}
	return out, nil
}

func (f *fakeVersionIndex) RefreshVersion(_ context.Context, version int) error {
	f.refreshed = version
	return nil
}
