package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"search_engine/searchapi/internal/elastic"
)

func TestSearchAcceptance(t *testing.T) {
	esURL := os.Getenv("ELASTICSEARCH_URL")
	if esURL == "" {
		t.Skip("ELASTICSEARCH_URL is not set")
	}
	indexName := "wiki_pages_searchapi_it_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	client, err := elastic.New(esURL, indexName)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := client.EnsureIndex(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.DeleteIndex(context.Background()); err != nil {
			t.Error(err)
		}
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
	if err := client.Index(ctx, docs); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(NewHandler(esSearch{client: client}))
	t.Cleanup(server.Close)

	found := searchHits(t, server.URL, "elasticsearch", 0, 10)
	titleHit, titleOK := hitByURL(found, titleURL)
	bodyHit, bodyOK := hitByURL(found, bodyURL)
	if !titleOK || !bodyOK {
		t.Fatalf("title or body hit missing: %+v", found)
	}
	if titleHit.Score <= bodyHit.Score {
		t.Fatalf("title score %v, body score %v", titleHit.Score, bodyHit.Score)
	}
	assertScoreOrder(t, found)
	assertHitFields(t, server.URL, "elasticsearch", 0, 10)

	full := searchHits(t, server.URL, "ranktoken", 0, 20)
	if len(full) != 15 {
		t.Fatalf("rank hits = %d", len(full))
	}
	assertScoreOrder(t, full)
	if _, ok := hitByURL(full, decoyURL); ok {
		t.Fatal("unrelated document was returned")
	}
	page1 := searchHits(t, server.URL, "ranktoken", 0, 10)
	page2 := searchHits(t, server.URL, "ranktoken", 10, 10)
	if len(page1) != 10 || len(page2) != 5 {
		t.Fatalf("pages = %d and %d", len(page1), len(page2))
	}
	if len(page2) >= len(page1) {
		t.Fatal("second page is not shorter")
	}
	seen := map[string]bool{}
	joined := append(append([]result(nil), page1...), page2...)
	if len(joined) != len(full) {
		t.Fatalf("joined %d, full %d", len(joined), len(full))
	}
	for i, hit := range joined {
		if seen[hit.URL] {
			t.Fatalf("duplicate url %s", hit.URL)
		}
		seen[hit.URL] = true
		if hit.URL != full[i].URL || hit.Score != full[i].Score {
			t.Fatalf("page hit %d = %+v, full = %+v", i, hit, full[i])
		}
	}
}

type result struct {
	Title string
	URL   string
	Score float64
}

func searchHits(t *testing.T, base, query string, from, size int) []result {
	t.Helper()
	payload := getJSON(t, base, query, from, size)
	hits := make([]result, len(payload))
	for i, hit := range payload {
		title, _ := hit["title"].(string)
		rawURL, _ := hit["url"].(string)
		score, _ := hit["score"].(float64)
		hits[i] = result{Title: title, URL: rawURL, Score: score}
	}
	return hits
}

func assertHitFields(t *testing.T, base, query string, from, size int) {
	t.Helper()
	for _, hit := range getJSON(t, base, query, from, size) {
		if len(hit) != 3 {
			t.Fatalf("hit fields = %#v", hit)
		}
		if _, ok := hit["title"].(string); !ok {
			t.Fatalf("title = %#v", hit["title"])
		}
		if _, ok := hit["url"].(string); !ok {
			t.Fatalf("url = %#v", hit["url"])
		}
		if _, ok := hit["score"].(float64); !ok {
			t.Fatalf("score = %#v", hit["score"])
		}
	}
}

func getJSON(t *testing.T, base, query string, from, size int) []map[string]any {
	t.Helper()
	rawURL := base + "/search?q=" + url.QueryEscape(query) +
		"&from=" + strconv.Itoa(from) + "&size=" + strconv.Itoa(size)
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
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("status %d: %s", resp.StatusCode, raw)
	}
	var payload struct {
		Hits []map[string]any `json:"hits"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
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
		if hits[i].Score > hits[i-1].Score {
			t.Fatalf("score increased at %d: %v then %v", i, hits[i-1].Score, hits[i].Score)
		}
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
