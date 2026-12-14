package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"search_engine/searchapi/internal/elastic"
)

func TestSearchAcceptance(t *testing.T) {
	esURL := os.Getenv("ELASTICSEARCH_URL")
	if esURL == "" {
		t.Skip("ELASTICSEARCH_URL is not set")
	}
	indexName := "wiki_pages_searchapi_it_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	client, err := elastic.New(esURL, indexName)
	require.NoError(t, err)
	ctx := context.Background()
	require.NoError(t, client.EnsureIndex(ctx))
	t.Cleanup(func() {
		assert.NoError(t, client.DeleteIndex(context.Background()))
	})

	const (
		titleURL = "https://en.wikipedia.org/wiki/Elasticsearch"
		bodyURL  = "https://en.wikipedia.org/wiki/River"
		decoyURL = "https://example.test/searchapi/minerals"
	)
	docs := []elastic.Document{
		{ID: 1, URL: titleURL, Title: "elasticsearch", Body: "notes about rivers and mountains"},
		{ID: 2, URL: bodyURL, Title: "River notes", Body: "elasticsearch"},
		{ID: 3, URL: decoyURL, Title: "Minerals", Body: "quartz and feldspar"},
	}
	for i := range 15 {
		docs = append(docs, elastic.Document{
			ID:    int64(10 + i),
			URL:   "https://example.test/searchapi/rank/" + strconv.Itoa(i),
			Title: "Page " + strconv.Itoa(i),
			Body:  strings.Repeat("ranktoken ", 15-i),
		})
	}
	require.NoError(t, client.Index(ctx, docs))

	e := New(esSearch{client: client})

	found := searchHits(t, e, "elasticsearch", 0, 10)
	titleHit, titleOK := hitByURL(found, titleURL)
	bodyHit, bodyOK := hitByURL(found, bodyURL)
	require.True(t, titleOK, "title hit missing: %+v", found)
	require.True(t, bodyOK, "body hit missing: %+v", found)
	assert.Greater(t, titleHit.Score, bodyHit.Score)
	assertScoreOrder(t, found)
	assertHitFields(t, e, "elasticsearch", 0, 10)

	full := searchHits(t, e, "ranktoken", 0, 20)
	require.Len(t, full, 15)
	assertScoreOrder(t, full)
	_, decoyOK := hitByURL(full, decoyURL)
	assert.False(t, decoyOK, "unrelated document was returned")

	page1 := searchHits(t, e, "ranktoken", 0, 10)
	page2 := searchHits(t, e, "ranktoken", 10, 10)
	require.Len(t, page1, 10)
	require.Len(t, page2, 5)
	assert.Less(t, len(page2), len(page1))

	seen := map[string]bool{}
	joined := append(append([]result(nil), page1...), page2...)
	require.Len(t, joined, len(full))
	for i, hit := range joined {
		assert.False(t, seen[hit.URL], "duplicate url %s", hit.URL)
		seen[hit.URL] = true
		assert.Equal(t, full[i], hit)
	}
}

type result struct {
	Title string
	URL   string
	Score float64
}

func searchHits(t *testing.T, e *echo.Echo, query string, from, size int) []result {
	t.Helper()
	payload := getJSON(t, e, query, from, size)
	hits := make([]result, len(payload))
	for i, hit := range payload {
		title, _ := hit["title"].(string)
		rawURL, _ := hit["url"].(string)
		score, _ := hit["score"].(float64)
		hits[i] = result{Title: title, URL: rawURL, Score: score}
	}
	return hits
}

func assertHitFields(t *testing.T, e *echo.Echo, query string, from, size int) {
	t.Helper()
	for _, hit := range getJSON(t, e, query, from, size) {
		assert.Len(t, hit, 3)
		assert.IsType(t, "", hit["title"])
		assert.IsType(t, "", hit["url"])
		assert.IsType(t, float64(0), hit["score"])
	}
}

func getJSON(t *testing.T, e *echo.Echo, query string, from, size int) []map[string]any {
	t.Helper()
	path := "/search?q=" + url.QueryEscape(query) +
		"&from=" + strconv.Itoa(from) + "&size=" + strconv.Itoa(size)
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var payload struct {
		Hits []map[string]any `json:"hits"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	return payload.Hits
}

func hitByURL(hits []result, rawURL string) (result, bool) {
	for _, hit := range hits {
		if hit.URL == rawURL {
			return hit, true
		}
	}
	return result{}, false
}

func assertScoreOrder(t *testing.T, hits []result) {
	t.Helper()
	for i := 1; i < len(hits); i++ {
		assert.GreaterOrEqual(t, hits[i-1].Score, hits[i].Score)
	}
}

type esSearch struct {
	client *elastic.Client
}

func (e esSearch) Search(ctx context.Context, query string, from, size int) ([]Hit, error) {
	rows, err := e.client.Search(ctx, query, from, size)
	if err != nil {
		return nil, err
	}
	hits := make([]Hit, len(rows))
	for i, row := range rows {
		hits[i] = Hit{Title: row.Title, URL: row.URL, Score: row.Score}
	}
	return hits, nil
}
