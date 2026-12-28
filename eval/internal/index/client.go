// Package index creates a temporary Elasticsearch index for the eval fixture.
package index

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

// Document is one fixture page written to the index.
type Document struct {
	ID        int64     `json:"id"`
	URL       string    `json:"url"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Embedding []float32 `json:"embedding,omitempty"`
}

// Client talks to the Elasticsearch HTTP API.
type Client struct {
	base     *url.URL
	physical string
	alias    string
	http     *http.Client
	dims     int
}

// New returns a client for a physical index and its alias.
func New(rawURL, physical, alias string, dims int) (*Client, error) {
	if physical == "" || alias == "" {
		return nil, fmt.Errorf("index and alias names are required")
	}
	if dims < 1 {
		return nil, fmt.Errorf("embedding dims must be positive")
	}
	base, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse elasticsearch url: %w", err)
	}
	if (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return nil, fmt.Errorf("elasticsearch url %q is not absolute", rawURL)
	}
	return &Client{
		base:     base,
		physical: physical,
		alias:    alias,
		http:     &http.Client{Timeout: defaultTimeout},
		dims:     dims,
	}, nil
}

// Alias is the name searchapi should read.
func (c *Client) Alias() string {
	return c.alias
}

// Create makes the physical index, writes docs, adds the alias and refreshes.
func (c *Client) Create(ctx context.Context, docs []Document) error {
	if err := c.createIndex(ctx); err != nil {
		return err
	}
	if err := c.bulk(ctx, docs); err != nil {
		return err
	}
	if err := c.putAlias(ctx); err != nil {
		return err
	}
	return c.refresh(ctx)
}

// Delete removes the physical index. A missing index is not an error.
func (c *Client) Delete(ctx context.Context) error {
	status, raw, err := c.do(ctx, http.MethodDelete, "/"+url.PathEscape(c.physical), nil)
	if err != nil {
		return err
	}
	if status == http.StatusOK || status == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("delete index %s: status %d: %s", c.physical, status, raw)
}

func (c *Client) createIndex(ctx context.Context) error {
	payload, err := json.Marshal(map[string]any{
		"mappings": map[string]any{
			"properties": map[string]any{
				"id":    map[string]string{"type": "long"},
				"url":   map[string]string{"type": "keyword"},
				"title": map[string]string{"type": "text"},
				"body":  map[string]string{"type": "text"},
				"embedding": map[string]any{
					"type":       "dense_vector",
					"dims":       c.dims,
					"index":      true,
					"similarity": "cosine",
				},
			},
		},
	})
	if err != nil {
		return err
	}
	status, raw, err := c.do(ctx, http.MethodPut, "/"+url.PathEscape(c.physical), payload)
	if err != nil {
		return err
	}
	if status == http.StatusOK || status == http.StatusCreated {
		return nil
	}
	return fmt.Errorf("create index %s: status %d: %s", c.physical, status, raw)
}

func (c *Client) bulk(ctx context.Context, docs []Document) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, doc := range docs {
		if len(doc.Embedding) != c.dims {
			return fmt.Errorf("document %d has %d dimensions, want %d", doc.ID, len(doc.Embedding), c.dims)
		}
		action := map[string]any{"index": map[string]any{"_id": fmt.Sprintf("%d", doc.ID)}}
		if err := enc.Encode(action); err != nil {
			return err
		}
		if err := enc.Encode(doc); err != nil {
			return err
		}
	}
	status, raw, err := c.do(ctx, http.MethodPost, "/"+url.PathEscape(c.physical)+"/_bulk?refresh=true", buf.Bytes())
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("bulk %s: status %d: %s", c.physical, status, raw)
	}
	var parsed struct {
		Errors bool `json:"errors"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return fmt.Errorf("decode bulk: %w", err)
	}
	if parsed.Errors {
		return fmt.Errorf("bulk %s reported item errors", c.physical)
	}
	return nil
}

func (c *Client) putAlias(ctx context.Context) error {
	payload, err := json.Marshal(map[string]any{
		"actions": []map[string]any{
			{"add": map[string]string{"index": c.physical, "alias": c.alias}},
		},
	})
	if err != nil {
		return err
	}
	status, raw, err := c.do(ctx, http.MethodPost, "/_aliases", payload)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("add alias %s: status %d: %s", c.alias, status, raw)
	}
	return nil
}

func (c *Client) refresh(ctx context.Context) error {
	status, raw, err := c.do(ctx, http.MethodPost, "/"+url.PathEscape(c.physical)+"/_refresh", nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("refresh %s: status %d: %s", c.physical, status, raw)
	}
	return nil
}

func (c *Client) do(ctx context.Context, method, path string, payload []byte) (int, string, error) {
	u := *c.base
	rawPath, rawQuery, _ := strings.Cut(path, "?")
	u.Path = strings.TrimRight(c.base.EscapedPath(), "/") + rawPath
	u.RawQuery = rawQuery
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return 0, "", err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, "", err
	}
	return resp.StatusCode, string(raw), nil
}
