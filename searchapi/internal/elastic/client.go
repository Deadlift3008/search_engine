// Package elastic searches an Elasticsearch index with BM25.
package elastic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultTimeout = 30 * time.Second

// Document is one page stored in the index.
type Document struct {
	ID    int64  `json:"id"`
	URL   string `json:"url"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

// Hit is one search result. Score is the BM25 value Elasticsearch returned.
type Hit struct {
	Title string
	URL   string
	Score float64
}

// Client talks to the Elasticsearch HTTP API.
type Client struct {
	base  *url.URL
	index string
	http  *http.Client
}

// New returns a client for rawURL and index.
func New(rawURL, index string) (*Client, error) {
	return NewWithHTTPClient(rawURL, index, &http.Client{Timeout: defaultTimeout})
}

// NewWithHTTPClient returns a client that uses httpClient.
func NewWithHTTPClient(rawURL, index string, httpClient *http.Client) (*Client, error) {
	if index == "" {
		return nil, fmt.Errorf("index name is empty")
	}
	if httpClient == nil {
		return nil, fmt.Errorf("nil http client")
	}
	base, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse elasticsearch url: %w", err)
	}
	if (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return nil, fmt.Errorf("elasticsearch url %q is not absolute", rawURL)
	}
	return &Client{base: base, index: index, http: httpClient}, nil
}

// EnsureIndex creates the index with the same text mapping the indexer uses.
// Creating it again is not an error. Text fields use the default BM25 similarity.
func (c *Client) EnsureIndex(ctx context.Context) error {
	status, raw, err := c.do(ctx, http.MethodHead, c.endpoint("/"+url.PathEscape(c.index), ""), nil)
	if err != nil {
		return err
	}
	if status == http.StatusOK {
		return nil
	}
	if status != http.StatusNotFound {
		return fmt.Errorf("head index %s: status %d: %s", c.index, status, raw)
	}
	payload, err := json.Marshal(map[string]any{
		"mappings": map[string]any{
			"properties": map[string]any{
				"id":    map[string]string{"type": "long"},
				"url":   map[string]string{"type": "keyword"},
				"title": map[string]string{"type": "text"},
				"body":  map[string]string{"type": "text"},
			},
		},
	})
	if err != nil {
		return err
	}
	status, raw, err = c.do(ctx, http.MethodPut, c.endpoint("/"+url.PathEscape(c.index), ""), payload)
	if err != nil {
		return err
	}
	if status == http.StatusOK || status == http.StatusCreated {
		return nil
	}
	if status == http.StatusBadRequest && strings.Contains(raw, "resource_already_exists_exception") {
		return nil
	}
	return fmt.Errorf("create index %s: status %d: %s", c.index, status, raw)
}

// Index stores docs and refreshes the index so the next search sees them.
func (c *Client) Index(ctx context.Context, docs []Document) error {
	if len(docs) == 0 {
		return nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, doc := range docs {
		action := map[string]any{
			"index": map[string]any{"_id": fmt.Sprintf("%d", doc.ID)},
		}
		if err := enc.Encode(action); err != nil {
			return err
		}
		if err := enc.Encode(doc); err != nil {
			return err
		}
	}
	status, raw, err := c.do(
		ctx,
		http.MethodPost,
		c.endpoint("/"+url.PathEscape(c.index)+"/_bulk", "refresh=true"),
		buf.Bytes(),
	)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("bulk %s: status %d: %s", c.index, status, raw)
	}
	var parsed struct {
		Errors bool `json:"errors"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return fmt.Errorf("decode bulk: %w", err)
	}
	if parsed.Errors {
		return fmt.Errorf("bulk %s reported item errors", c.index)
	}
	return nil
}

// DeleteIndex removes the index. A missing index is not an error.
func (c *Client) DeleteIndex(ctx context.Context) error {
	status, raw, err := c.do(ctx, http.MethodDelete, c.endpoint("/"+url.PathEscape(c.index), ""), nil)
	if err != nil {
		return err
	}
	if status == http.StatusOK || status == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("delete index %s: status %d: %s", c.index, status, raw)
}

// Search runs a BM25 multi_match over title and body.
// A title match is weighted three times a body match. Hits are ordered by score.
func (c *Client) Search(ctx context.Context, query string, from, size int) ([]Hit, error) {
	payload, err := searchBody(query, from, size)
	if err != nil {
		return nil, err
	}
	status, raw, err := c.do(
		ctx,
		http.MethodPost,
		c.endpoint("/"+url.PathEscape(c.index)+"/_search", ""),
		payload,
	)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("search %s: status %d: %s", c.index, status, raw)
	}
	var parsed struct {
		Hits struct {
			Hits []struct {
				Score  float64 `json:"_score"`
				Source struct {
					Title string `json:"title"`
					URL   string `json:"url"`
				} `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, fmt.Errorf("decode search: %w", err)
	}
	hits := make([]Hit, 0, len(parsed.Hits.Hits))
	for _, row := range parsed.Hits.Hits {
		hits = append(hits, Hit{
			Title: row.Source.Title,
			URL:   row.Source.URL,
			Score: row.Score,
		})
	}
	return hits, nil
}

func searchBody(query string, from, size int) ([]byte, error) {
	body := map[string]any{
		"from":    from,
		"size":    size,
		"_source": []string{"title", "url"},
		"query": map[string]any{
			"multi_match": map[string]any{
				"query":  query,
				"fields": []string{"title^3", "body^1"},
				"type":   "best_fields",
			},
		},
	}
	return json.Marshal(body)
}

func (c *Client) endpoint(path, rawQuery string) string {
	u := *c.base
	u.Path = strings.TrimRight(c.base.EscapedPath(), "/") + path
	u.RawQuery = rawQuery
	u.Fragment = ""
	return u.String()
}

func (c *Client) do(ctx context.Context, method, rawURL string, payload []byte) (status int, raw string, err error) {
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return 0, "", err
	}
	if payload != nil {
		if strings.Contains(rawURL, "/_bulk") {
			req.Header.Set("Content-Type", "application/x-ndjson")
		} else {
			req.Header.Set("Content-Type", "application/json")
		}
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		if cerr := resp.Body.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()
	limited, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		return resp.StatusCode, "", readErr
	}
	return resp.StatusCode, string(limited), nil
}
