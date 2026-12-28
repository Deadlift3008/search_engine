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
	e := New(rejectSearch{}, rejectEmbed{}, rejectKNN{}, DefaultLimits())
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
	}, rejectEmbed{}, rejectKNN{}, DefaultLimits())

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

func TestSemanticRejectsBadQuery(t *testing.T) {
	e := New(rejectSearch{}, rejectEmbed{}, rejectKNN{}, DefaultLimits())
	cases := []string{
		"/semantic",
		"/semantic?q=",
		"/semantic?q=engines&k=0",
		"/semantic?q=engines&k=101",
		"/semantic?q=engines&k=nope",
	}
	for _, path := range cases {
		t.Run(path, func(t *testing.T) {
			rec := request(e, path)
			assert.Equal(t, http.StatusBadRequest, rec.Code)
		})
	}
}

func TestSemanticKeepsScoreOrder(t *testing.T) {
	var gotText string
	var gotK int
	e := New(rejectSearch{}, fakeEmbed{
		fn: func(_ context.Context, text string) ([]float32, error) {
			gotText = text
			return make([]float32, 384), nil
		},
	}, fakeKNN{
		fn: func(_ context.Context, vector []float32, k int) ([]Hit, error) {
			assert.Len(t, vector, 384)
			gotK = k
			return []Hit{
				{Title: "Search Engine", URL: "https://en.wikipedia.org/wiki/Search_engine", Score: 0.93},
				{Title: "Lucene", URL: "https://en.wikipedia.org/wiki/Lucene", Score: 0.81},
			}, nil
		},
	}, DefaultLimits())

	rec := request(e, "/semantic?q=how+search+engines+work")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "how search engines work", gotText)
	assert.Equal(t, 10, gotK)

	var payload struct {
		Hits []Hit `json:"hits"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	require.Len(t, payload.Hits, 2)
	assert.Equal(t, "Search Engine", payload.Hits[0].Title)
	assert.Greater(t, payload.Hits[0].Score, payload.Hits[1].Score)
}

func TestSearchUsesConfiguredLimits(t *testing.T) {
	limits := Limits{DefaultFrom: 2, DefaultSize: 5, MaxSize: 20, DefaultK: 4, MaxK: 8}
	var gotFrom, gotSize int
	e := New(fakeSearch{
		fn: func(_ context.Context, _ string, from, size int) ([]Hit, error) {
			gotFrom = from
			gotSize = size
			return []Hit{}, nil
		},
	}, rejectEmbed{}, rejectKNN{}, limits)

	rec := request(e, "/search?q=elasticsearch")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 2, gotFrom)
	assert.Equal(t, 5, gotSize)

	rec = request(e, "/search?q=elasticsearch&size=21")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "size must be from 1 to 20")
}

func TestSemanticUsesConfiguredLimits(t *testing.T) {
	limits := Limits{DefaultFrom: 0, DefaultSize: 10, MaxSize: 100, DefaultK: 4, MaxK: 8}
	var gotK int
	e := New(rejectSearch{}, fakeEmbed{
		fn: func(_ context.Context, _ string) ([]float32, error) {
			return make([]float32, 384), nil
		},
	}, fakeKNN{
		fn: func(_ context.Context, _ []float32, k int) ([]Hit, error) {
			gotK = k
			return []Hit{}, nil
		},
	}, limits)

	rec := request(e, "/semantic?q=engines")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 4, gotK)

	rec = request(e, "/semantic?q=engines&k=9")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "k must be from 1 to 8")
}

func TestMetricsCountSuccessBadRequestAndEmpty(t *testing.T) {
	e := New(fakeSearch{
		fn: func(_ context.Context, query string, _, _ int) ([]Hit, error) {
			if query == "missing" {
				return []Hit{}, nil
			}
			return []Hit{{Title: "Elasticsearch", URL: "https://en.wikipedia.org/wiki/Elasticsearch", Score: 1}}, nil
		},
	}, rejectEmbed{}, rejectKNN{}, DefaultLimits())

	require.Equal(t, http.StatusOK, request(e, "/search?q=elasticsearch").Code)
	require.Equal(t, http.StatusBadRequest, request(e, "/search").Code)
	require.Equal(t, http.StatusOK, request(e, "/search?q=missing").Code)

	rec := request(e, "/metrics")
	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, `search_requests_total{endpoint="search"} 3`)
	assert.Contains(t, body, `search_errors_total{endpoint="search",code="400"} 1`)
	assert.Contains(t, body, `search_empty_total{endpoint="search"} 1`)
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

type rejectEmbed struct{}

func (rejectEmbed) Embed(context.Context, string) ([]float32, error) {
	return nil, nil
}

type rejectKNN struct{}

func (rejectKNN) KNN(context.Context, []float32, int) ([]Hit, error) {
	return nil, nil
}

type fakeEmbed struct {
	fn func(ctx context.Context, text string) ([]float32, error)
}

func (f fakeEmbed) Embed(ctx context.Context, text string) ([]float32, error) {
	return f.fn(ctx, text)
}

type fakeKNN struct {
	fn func(ctx context.Context, vector []float32, k int) ([]Hit, error)
}

func (f fakeKNN) KNN(ctx context.Context, vector []float32, k int) ([]Hit, error) {
	return f.fn(ctx, vector, k)
}

func request(e http.Handler, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}
