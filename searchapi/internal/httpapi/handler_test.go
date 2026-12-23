package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchRejectsBadQuery(t *testing.T) {
	e := New(rejectSearch{})
	cases := []string{
		"/search",
		"/search?q=",
		"/search?q=elasticsearch&from=-1",
		"/search?q=elasticsearch&size=0",
		"/search?q=elasticsearch&size=101",
	}
	for _, path := range cases {
		t.Run(path, func(t *testing.T) {
			rec := request(e, path)
			assert.Equal(t, http.StatusBadRequest, rec.Code)
		})
	}
}

func TestSearchDefaults(t *testing.T) {
	var gotFrom, gotSize int
	e := New(fakeSearch{
		fn: func(_ context.Context, query string, from, size int) ([]Hit, error) {
			assert.Equal(t, "elasticsearch", query)
			gotFrom = from
			gotSize = size
			return []Hit{{Title: "Elasticsearch", URL: "https://en.wikipedia.org/wiki/Elasticsearch", Score: 12.3}}, nil
		},
	})

	rec := request(e, "/search?q=elasticsearch")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 0, gotFrom)
	assert.Equal(t, 10, gotSize)

	var payload struct {
		Hits []map[string]any `json:"hits"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	require.Len(t, payload.Hits, 1)
	hit := payload.Hits[0]
	assert.Len(t, hit, 3)
	assert.Equal(t, "Elasticsearch", hit["title"])
	assert.Equal(t, "https://en.wikipedia.org/wiki/Elasticsearch", hit["url"])
	assert.IsType(t, float64(0), hit["score"])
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

func request(e http.Handler, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}
