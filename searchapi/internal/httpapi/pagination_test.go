package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"search_engine/searchapi/internal/elastic"
)

func TestSearchPagination(t *testing.T) {
	const (
		pages     = 25
		pageSize  = 10
		decoyURL  = "https://example.test/searchapi/pagination/decoy"
		queryText = "pagetoken"
	)
	docs := make([]elastic.Document, 0, pages+1)
	for i := range pages {
		docs = append(docs, elastic.Document{
			ID:    int64(i + 1),
			URL:   "https://example.test/searchapi/pagination/" + strconv.Itoa(i),
			Title: "Pagination " + strconv.Itoa(i),
			Body:  strings.Repeat(queryText+" ", pages-i),
		})
	}
	docs = append(docs, elastic.Document{
		ID:    100,
		URL:   decoyURL,
		Title: "Other topic",
		Body:  "quartz and feldspar",
	})

	e := openSearch(t, docs)
	full := searchHits(t, e, queryText, 0, pages)
	require.Len(t, full, pages)
	assertScoreOrder(t, full)
	_, decoyOK := hitByURL(full, decoyURL)
	assert.False(t, decoyOK, "unrelated document was returned")

	var joined []result
	seen := map[string]bool{}
	for from := 0; from < pages; from += pageSize {
		page := searchHits(t, e, queryText, from, pageSize)
		again := searchHits(t, e, queryText, from, pageSize)
		assert.Equal(t, page, again)
		if from+pageSize < pages {
			require.Len(t, page, pageSize)
		} else {
			require.Len(t, page, pages-from)
			assert.Less(t, len(page), pageSize)
		}
		assertScoreOrder(t, page)
		for _, hit := range page {
			assert.False(t, seen[hit.URL], "duplicate url %s", hit.URL)
			seen[hit.URL] = true
		}
		joined = append(joined, page...)
	}
	assert.Equal(t, full, joined)

	middleFrom, middleSize := 7, 5
	assert.Equal(t, full[middleFrom:middleFrom+middleSize], searchHits(t, e, queryText, middleFrom, middleSize))
	assert.Equal(t, full[0], searchHits(t, e, queryText, 0, 1)[0])

	path := "/search?q=" + url.QueryEscape(queryText) + "&from=" + strconv.Itoa(pages) + "&size=" + strconv.Itoa(pageSize)
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"hits":[]}`, rec.Body.String())
}
