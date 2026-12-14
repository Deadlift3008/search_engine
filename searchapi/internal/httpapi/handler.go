// Package httpapi serves GET /search over an Elasticsearch index.
package httpapi

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
)

const (
	defaultFrom = 0
	defaultSize = 10
	maxSize     = 100
)

// Hit is one row of the search response.
type Hit struct {
	Title string  `json:"title"`
	URL   string  `json:"url"`
	Score float64 `json:"score"`
}

// Searcher runs one BM25 query.
type Searcher interface {
	Search(ctx context.Context, query string, from, size int) ([]Hit, error)
}

// NewHandler serves GET /search.
func NewHandler(search Searcher) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /search", func(w http.ResponseWriter, r *http.Request) {
		query, from, size, err := parseQuery(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		hits, err := search.Search(r.Context(), query, from, size)
		if err != nil {
			log.Printf("search: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "search failed"})
			return
		}
		if hits == nil {
			hits = []Hit{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"hits": hits})
	})
	return mux
}

func parseQuery(r *http.Request) (string, int, int, error) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		return "", 0, 0, errParam("q is required")
	}
	from := defaultFrom
	if raw := r.URL.Query().Get("from"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			return "", 0, 0, errParam("from must be >= 0")
		}
		from = n
	}
	size := defaultSize
	if raw := r.URL.Query().Get("size"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxSize {
			return "", 0, 0, errParam("size must be from 1 to 100")
		}
		size = n
	}
	return query, from, size, nil
}

type paramError struct {
	msg string
}

func errParam(msg string) error {
	return paramError{msg: msg}
}

func (e paramError) Error() string {
	return e.msg
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(body); err != nil {
		log.Printf("write json: %v", err)
	}
}
