package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSearchRejectsBadQuery(t *testing.T) {
	server := httptest.NewServer(NewHandler(rejectSearch{}))
	t.Cleanup(server.Close)

	cases := []string{
		"/search",
		"/search?q=",
		"/search?q=elasticsearch&from=-1",
		"/search?q=elasticsearch&size=0",
		"/search?q=elasticsearch&size=101",
	}
	for _, path := range cases {
		t.Run(path, func(t *testing.T) {
			status := getStatus(t, server.URL+path)
			if status != http.StatusBadRequest {
				t.Fatalf("status = %d", status)
			}
		})
	}
}

func TestSearchDefaults(t *testing.T) {
	var gotFrom, gotSize int
	server := httptest.NewServer(NewHandler(fakeSearch{
		fn: func(_ context.Context, query string, from, size int) ([]Hit, error) {
			if query != "elasticsearch" {
				t.Errorf("query = %q", query)
			}
			gotFrom = from
			gotSize = size
			return []Hit{{Title: "Elasticsearch", URL: "https://en.wikipedia.org/wiki/Elasticsearch", Score: 12.3}}, nil
		},
	}))
	t.Cleanup(server.Close)

	req, err := http.NewRequest(http.MethodGet, server.URL+"/search?q=elasticsearch", nil)
	if err != nil {
		t.Fatal(err)
	}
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
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if gotFrom != 0 || gotSize != 10 {
		t.Fatalf("from=%d size=%d", gotFrom, gotSize)
	}
	var payload struct {
		Hits []map[string]any `json:"hits"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Hits) != 1 {
		t.Fatalf("hits = %d", len(payload.Hits))
	}
	hit := payload.Hits[0]
	if len(hit) != 3 || hit["title"] != "Elasticsearch" || hit["url"] != "https://en.wikipedia.org/wiki/Elasticsearch" {
		t.Fatalf("hit = %#v", hit)
	}
	if _, ok := hit["score"].(float64); !ok {
		t.Fatalf("score = %#v", hit["score"])
	}
}

type rejectSearch struct{}

func (rejectSearch) Search(context.Context, string, int, int) ([]Hit, error) {
	return nil, nil
}

type fakeSearch struct {
	fn func(ctx context.Context, query string, from, size int) ([]Hit, error)
}

func (f fakeSearch) Search(ctx context.Context, query string, from, size int) ([]Hit, error) {
	return f.fn(ctx, query, from, size)
}

func getStatus(t *testing.T, rawURL string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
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
	return resp.StatusCode
}
