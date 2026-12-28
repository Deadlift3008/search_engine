package metrics

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestObserveCountsSuccessErrorAndEmpty(t *testing.T) {
	reg := New()
	reg.Observe("search", http.StatusOK, 2, 10*time.Millisecond)
	reg.Observe("search", http.StatusBadRequest, 0, 2*time.Millisecond)
	reg.Observe("search", http.StatusOK, 0, 4*time.Millisecond)

	got := reg.Snapshot()
	assert.Contains(t, got, `search_requests_total{endpoint="search"} 3`)
	assert.Contains(t, got, `search_errors_total{endpoint="search",code="400"} 1`)
	assert.Contains(t, got, `search_empty_total{endpoint="search"} 1`)
	assert.Contains(t, got, `search_duration_ms_count{endpoint="search"} 3`)
}

func TestServeHTTPWritesSnapshot(t *testing.T) {
	reg := New()
	reg.Observe("semantic", http.StatusOK, 1, time.Millisecond)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reg.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `search_requests_total{endpoint="semantic"} 1`)
}
