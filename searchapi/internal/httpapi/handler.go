// Package httpapi serves GET /search and GET /semantic over an Elasticsearch index.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"
)

const (
	defaultFrom = 0
	defaultSize = 10
	maxSize     = 100
	defaultK    = 10
	maxK        = 100
)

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

// New returns an Echo server that serves GET /search and GET /semantic.
func New(search Searcher, embed Embedder, knn KNN) *echo.Echo {
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true
	e.JSONSerializer = noEscapeJSON{}
	e.GET("/search", handleSearch(search))
	e.GET("/semantic", handleSemantic(embed, knn))
	return e
}

func handleSearch(search Searcher) echo.HandlerFunc {
	return func(c echo.Context) error {
		query, from, size, err := parseQuery(c)
		if err != nil {
			log.Printf("bad request: %v", err)
			return c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
		}
		hits, err := search.Search(c.Request().Context(), query, from, size)
		if err != nil {
			log.Printf("elasticsearch: %v", err)
			return c.JSON(http.StatusBadGateway, errorResponse{Error: "search failed"})
		}
		if hits == nil {
			hits = []Hit{}
		}
		log.Printf("q=%q from=%d size=%d hits=%d", query, from, size, len(hits))
		return c.JSON(http.StatusOK, searchResponse{Hits: hits})
	}
}

func handleSemantic(embed Embedder, knn KNN) echo.HandlerFunc {
	return func(c echo.Context) error {
		query, k, err := parseSemantic(c)
		if err != nil {
			log.Printf("bad request: %v", err)
			return c.JSON(http.StatusBadRequest, errorResponse{Error: err.Error()})
		}
		vector, err := embed.Embed(c.Request().Context(), query)
		if err != nil {
			log.Printf("embedding: %v", err)
			return c.JSON(http.StatusBadGateway, errorResponse{Error: "search failed"})
		}
		hits, err := knn.KNN(c.Request().Context(), vector, k)
		if err != nil {
			log.Printf("elasticsearch: %v", err)
			return c.JSON(http.StatusBadGateway, errorResponse{Error: "search failed"})
		}
		if hits == nil {
			hits = []Hit{}
		}
		log.Printf("semantic q=%q k=%d hits=%d", query, k, len(hits))
		return c.JSON(http.StatusOK, searchResponse{Hits: hits})
	}
}

func parseSemantic(c echo.Context) (string, int, error) {
	query := strings.TrimSpace(c.QueryParam("q"))
	if query == "" {
		return "", 0, errors.New("q is required")
	}
	k := defaultK
	if raw := c.QueryParam("k"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxK {
			return "", 0, errors.New("k must be from 1 to 100")
		}
		k = n
	}
	return query, k, nil
}

func parseQuery(c echo.Context) (string, int, int, error) {
	query := strings.TrimSpace(c.QueryParam("q"))
	if query == "" {
		return "", 0, 0, errors.New("q is required")
	}
	from := defaultFrom
	if raw := c.QueryParam("from"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			return "", 0, 0, errors.New("from must be >= 0")
		}
		from = n
	}
	size := defaultSize
	if raw := c.QueryParam("size"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxSize {
			return "", 0, 0, errors.New("size must be from 1 to 100")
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
