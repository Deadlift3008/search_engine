// Package httpapi serves GET /search and GET /semantic over an Elasticsearch index.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"search_engine/searchapi/internal/metrics"
)

// Limits are the defaults and caps for GET /search and GET /semantic.
type Limits struct {
	DefaultFrom int
	DefaultSize int
	MaxSize     int
	DefaultK    int
	MaxK        int
}

// DefaultLimits matches the historical search defaults.
func DefaultLimits() Limits {
	return Limits{
		DefaultFrom: 0,
		DefaultSize: 10,
		MaxSize:     100,
		DefaultK:    10,
		MaxK:        100,
	}
}

// Hit is one row of the search response.
type Hit struct {
	Title string  `json:"title"`
	URL   string  `json:"url"`
	Score float64 `json:"score"`
}

type searchResponse struct {
	Hits []Hit `json:"hits"`
}

type errorResponse struct {
	Error string `json:"error"`
}

// Searcher runs one BM25 query.
type Searcher interface {
	Search(ctx context.Context, query string, from, size int) ([]Hit, error)
}

// Embedder turns the query text into a vector.
type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}

// KNN finds the nearest documents to a query vector.
type KNN interface {
	KNN(ctx context.Context, vector []float32, k int) ([]Hit, error)
}

// New returns an Echo server that serves GET /search, GET /semantic and GET /metrics.
func New(search Searcher, embed Embedder, knn KNN, limits Limits) *echo.Echo {
	return NewWithMetrics(search, embed, knn, limits, metrics.New())
}

// NewWithMetrics returns the same server and records request metrics in stats.
func NewWithMetrics(search Searcher, embed Embedder, knn KNN, limits Limits, stats *metrics.Registry) *echo.Echo {
	if stats == nil {
		stats = metrics.New()
	}
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true
	e.JSONSerializer = noEscapeJSON{}
	e.GET("/search", handleSearch(search, limits, stats))
	e.GET("/semantic", handleSemantic(embed, knn, limits, stats))
	e.GET("/metrics", echo.WrapHandler(stats))
	return e
}

func handleSearch(search Searcher, limits Limits, stats *metrics.Registry) echo.HandlerFunc {
	return func(c echo.Context) error {
		start := time.Now()
		query, from, size, err := parseQuery(c, limits)
		if err != nil {
			log.Printf("bad request: %v", err)
			stats.Observe("search", http.StatusBadRequest, 0, time.Since(start))
			return c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
		}
		hits, err := search.Search(c.Request().Context(), query, from, size)
		if err != nil {
			log.Printf("elasticsearch: %v", err)
			stats.Observe("search", http.StatusBadGateway, 0, time.Since(start))
			return c.JSON(http.StatusBadGateway, errorResponse{Error: "search failed"})
		}
		if hits == nil {
			hits = []Hit{}
		}
		took := time.Since(start)
		stats.Observe("search", http.StatusOK, len(hits), took)
		log.Printf("q=%q from=%d size=%d hits=%d took=%s", query, from, size, len(hits), took)
		return c.JSON(http.StatusOK, searchResponse{Hits: hits})
	}
}

func handleSemantic(embed Embedder, knn KNN, limits Limits, stats *metrics.Registry) echo.HandlerFunc {
	return func(c echo.Context) error {
		start := time.Now()
		query, k, err := parseSemantic(c, limits)
		if err != nil {
			log.Printf("bad request: %v", err)
			stats.Observe("semantic", http.StatusBadRequest, 0, time.Since(start))
			return c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
		}
		vector, err := embed.Embed(c.Request().Context(), query)
		if err != nil {
			log.Printf("embedding: %v", err)
			stats.Observe("semantic", http.StatusBadGateway, 0, time.Since(start))
			return c.JSON(http.StatusBadGateway, errorResponse{Error: "search failed"})
		}
		hits, err := knn.KNN(c.Request().Context(), vector, k)
		if err != nil {
			log.Printf("elasticsearch: %v", err)
			stats.Observe("semantic", http.StatusBadGateway, 0, time.Since(start))
			return c.JSON(http.StatusBadGateway, errorResponse{Error: "search failed"})
		}
		if hits == nil {
			hits = []Hit{}
		}
		took := time.Since(start)
		stats.Observe("semantic", http.StatusOK, len(hits), took)
		log.Printf("semantic q=%q k=%d hits=%d took=%s", query, k, len(hits), took)
		return c.JSON(http.StatusOK, searchResponse{Hits: hits})
	}
}

func parseSemantic(c echo.Context, limits Limits) (string, int, error) {
	query := strings.TrimSpace(c.QueryParam("q"))
	if query == "" {
		return "", 0, errors.New("q is required")
	}
	k := limits.DefaultK
	if raw := c.QueryParam("k"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > limits.MaxK {
			return "", 0, fmt.Errorf("k must be from 1 to %d", limits.MaxK)
		}
		k = n
	}
	return query, k, nil
}

func parseQuery(c echo.Context, limits Limits) (string, int, int, error) {
	query := strings.TrimSpace(c.QueryParam("q"))
	if query == "" {
		return "", 0, 0, errors.New("q is required")
	}
	from := limits.DefaultFrom
	if raw := c.QueryParam("from"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			return "", 0, 0, errors.New("from must be >= 0")
		}
		from = n
	}
	size := limits.DefaultSize
	if raw := c.QueryParam("size"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > limits.MaxSize {
			return "", 0, 0, fmt.Errorf("size must be from 1 to %d", limits.MaxSize)
		}
		size = n
	}
	return query, from, size, nil
}

// noEscapeJSON writes JSON without turning &, < and > into escapes.
type noEscapeJSON struct{}

func (noEscapeJSON) Serialize(c echo.Context, value any, indent string) error {
	enc := json.NewEncoder(c.Response())
	enc.SetEscapeHTML(false)
	if indent != "" {
		enc.SetIndent("", indent)
	}
	return enc.Encode(value)
}

func (noEscapeJSON) Deserialize(c echo.Context, value any) error {
	return json.NewDecoder(c.Request().Body).Decode(value)
}
