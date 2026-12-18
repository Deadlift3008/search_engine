// Package elastic writes search documents to an Elasticsearch index.
package elastic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const defaultTimeout = 30 * time.Second

// EmbeddingDims is the width of the dense_vector field.
const EmbeddingDims = 384

// Document is one page stored in the index.
type Document struct {
	ID        int64     `json:"id"`
	URL       string    `json:"url"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Embedding []float32 `json:"embedding,omitempty"`
}

// Item is the result of indexing one document in a bulk request.
type Item struct {
	ID     int64
	OK     bool
	Reason string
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

// EnsureIndex creates the index and its mapping when the index is missing.
// An existing index receives the embedding field when it does not have one yet.
// Creating it again is not an error.
func (c *Client) EnsureIndex(ctx context.Context) error {
	status, raw, err := c.do(ctx, http.MethodHead, c.endpoint("/"+url.PathEscape(c.index)), nil, "")
	if err != nil {
		return err
	}
	if status == http.StatusOK {
		return c.putEmbeddingMapping(ctx)
	}
	if status != http.StatusNotFound {
		return fmt.Errorf("head index %s: status %d: %s", c.index, status, raw)
	}

	body := map[string]any{
		"mappings": map[string]any{
			"properties": indexProperties(),
		},
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	status, raw, err = c.do(ctx, http.MethodPut, c.endpoint("/"+url.PathEscape(c.index)), payload, "application/json")
	if err != nil {
		return err
	}
	if status == http.StatusOK || status == http.StatusCreated {
		return nil
	}
	if status == http.StatusBadRequest && strings.Contains(raw, "resource_already_exists_exception") {
		return c.putEmbeddingMapping(ctx)
	}
	return fmt.Errorf("create index %s: status %d: %s", c.index, status, raw)
}

func (c *Client) putEmbeddingMapping(ctx context.Context) error {
	payload, err := json.Marshal(map[string]any{
		"properties": map[string]any{
			"embedding": embeddingProperty(),
		},
	})
	if err != nil {
		return err
	}
	path := "/" + url.PathEscape(c.index) + "/_mapping"
	status, raw, err := c.do(ctx, http.MethodPut, c.endpoint(path), payload, "application/json")
	if err != nil {
		return err
	}
	if status == http.StatusOK {
		return nil
	}
	return fmt.Errorf("map embedding on %s: status %d: %s", c.index, status, raw)
}

func indexProperties() map[string]any {
	return map[string]any{
		"id":        map[string]string{"type": "long"},
		"url":       map[string]string{"type": "keyword"},
		"title":     map[string]string{"type": "text"},
		"body":      map[string]string{"type": "text"},
		"embedding": embeddingProperty(),
	}
}

func embeddingProperty() map[string]any {
	return map[string]any{
		"type":       "dense_vector",
		"dims":       EmbeddingDims,
		"index":      true,
		"similarity": "cosine",
	}
}

// Bulk indexes docs in one request. The Elasticsearch _id is the document id.
// Each item reports whether that document was accepted.
func (c *Client) Bulk(ctx context.Context, docs []Document) ([]Item, error) {
	if len(docs) == 0 {
		return nil, nil
	}
	payload, err := bulkBody(c.index, docs)
	if err != nil {
		return nil, err
	}
	status, raw, err := c.do(
		ctx,
		http.MethodPost,
		c.endpoint("/"+url.PathEscape(c.index)+"/_bulk"),
		payload,
		"application/x-ndjson",
	)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("bulk %s: status %d: %s", c.index, status, raw)
	}
	return parseBulk(raw, docs)
}

// Get reads one document by id. found is false when Elasticsearch has no such id.
func (c *Client) Get(ctx context.Context, id int64) (doc Document, version int64, found bool, err error) {
	path := "/" + url.PathEscape(c.index) + "/_doc/" + strconv.FormatInt(id, 10)
	status, raw, err := c.do(ctx, http.MethodGet, c.endpoint(path), nil, "")
	if err != nil {
		return Document{}, 0, false, err
	}
	if status == http.StatusNotFound {
		return Document{}, 0, false, nil
	}
	if status != http.StatusOK {
		return Document{}, 0, false, fmt.Errorf("get %d: status %d: %s", id, status, raw)
	}
	var hit struct {
		Version int64    `json:"_version"`
		Found   bool     `json:"found"`
		Source  Document `json:"_source"`
	}
	if err := json.Unmarshal([]byte(raw), &hit); err != nil {
		return Document{}, 0, false, fmt.Errorf("decode get %d: %w", id, err)
	}
	return hit.Source, hit.Version, hit.Found, nil
}

// DeleteIndex removes the index. A missing index is not an error.
func (c *Client) DeleteIndex(ctx context.Context) error {
	status, raw, err := c.do(ctx, http.MethodDelete, c.endpoint("/"+url.PathEscape(c.index)), nil, "")
	if err != nil {
		return err
	}
	if status == http.StatusOK || status == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("delete index %s: status %d: %s", c.index, status, raw)
}

func (c *Client) endpoint(path string) string {
	u := *c.base
	basePath := strings.TrimRight(c.base.EscapedPath(), "/")
	u.Path = basePath + path
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func (c *Client) do(ctx context.Context, method, rawURL string, payload []byte, contentType string) (status int, raw string, err error) {
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return 0, "", err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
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

func bulkBody(index string, docs []Document) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, doc := range docs {
		action := map[string]any{
			"index": map[string]any{
				"_index": index,
				"_id":    strconv.FormatInt(doc.ID, 10),
			},
		}
		if err := enc.Encode(action); err != nil {
			return nil, fmt.Errorf("encode bulk action: %w", err)
		}
		if err := enc.Encode(doc); err != nil {
			return nil, fmt.Errorf("encode bulk document: %w", err)
		}
	}
	return buf.Bytes(), nil
}

type bulkResponse struct {
	Items []struct {
		Index struct {
			ID     string `json:"_id"`
			Status int    `json:"status"`
			Error  *struct {
				Type   string `json:"type"`
				Reason string `json:"reason"`
			} `json:"error"`
		} `json:"index"`
	} `json:"items"`
}

func parseBulk(raw string, docs []Document) ([]Item, error) {
	var parsed bulkResponse
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, fmt.Errorf("decode bulk response: %w", err)
	}
	if len(parsed.Items) != len(docs) {
		return nil, fmt.Errorf("bulk response has %d items for %d documents", len(parsed.Items), len(docs))
	}
	items := make([]Item, len(docs))
	for i, row := range parsed.Items {
		id, err := strconv.ParseInt(row.Index.ID, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("bulk item %d: %w", i, err)
		}
		if id != docs[i].ID {
			return nil, fmt.Errorf("bulk item %d id %d, want %d", i, id, docs[i].ID)
		}
		item := Item{ID: id}
		switch row.Index.Status {
		case http.StatusOK, http.StatusCreated:
			item.OK = true
		default:
			if row.Index.Error != nil {
				item.Reason = row.Index.Error.Type + ": " + row.Index.Error.Reason
			} else {
				item.Reason = fmt.Sprintf("status %d", row.Index.Status)
			}
		}
		items[i] = item
	}
	return items, nil
}
