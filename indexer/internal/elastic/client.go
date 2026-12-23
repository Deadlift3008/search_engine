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

	"search_engine/indexer/internal/schema"
)

const (
	defaultTimeout = 30 * time.Second
	readyTimeout   = 10 * time.Second
)

// Document is one page stored in the index.
type Document = schema.Document

// Item is the result of indexing one document in a bulk request.
type Item struct {
	ID     int64
	OK     bool
	Reason string
}

// Client talks to the Elasticsearch HTTP API.
type Client struct {
	base           *url.URL
	index          string
	http           *http.Client
	embeddingModel string
	embeddingDims  int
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
	return &Client{
		base:           base,
		index:          index,
		http:           httpClient,
		embeddingModel: schema.DefaultEmbeddingModel,
		embeddingDims:  schema.DefaultEmbeddingDims,
	}, nil
}

// WithEmbedding returns a client that creates indexes for model and dims.
func (c *Client) WithEmbedding(model string, dims int) (*Client, error) {
	if model == "" {
		return nil, fmt.Errorf("embedding model is empty")
	}
	if dims < 1 {
		return nil, fmt.Errorf("embedding dims must be positive")
	}
	clone := *c
	clone.embeddingModel = model
	clone.embeddingDims = dims
	return &clone, nil
}

// EnsureIndex creates the current physical index and alias when they are missing.
// An alias that already points at the current schema version is left unchanged.
// An alias that points at another version is an error.
func (c *Client) EnsureIndex(ctx context.Context) error {
	target, found, err := c.aliasTarget(ctx)
	if err != nil {
		return err
	}
	if found {
		if err := c.requireVersion(ctx, target, schema.Version); err != nil {
			return err
		}
		return c.WaitReady(ctx, target)
	}
	status, raw, err := c.do(ctx, http.MethodHead, c.endpoint("/"+url.PathEscape(c.index)), nil, "")
	if err != nil {
		return err
	}
	if status == http.StatusOK {
		return fmt.Errorf("index %s exists; delete it before creating alias %s", c.index, c.index)
	}
	if status != http.StatusNotFound {
		return fmt.Errorf("head index %s: status %d: %s", c.index, status, raw)
	}
	if err := c.createPhysical(ctx, schema.Version, true); err != nil {
		return err
	}
	return c.ReadyAlias(ctx)
}

// CreateVersion creates the physical index for version without changing the alias.
func (c *Client) CreateVersion(ctx context.Context, version int) error {
	return c.createPhysical(ctx, version, false)
}

// Switch moves the alias to the physical index of version.
func (c *Client) Switch(ctx context.Context, version int) error {
	physical := schema.PhysicalIndexVersion(c.index, version)
	status, raw, err := c.do(ctx, http.MethodHead, c.endpoint("/"+url.PathEscape(physical)), nil, "")
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return fmt.Errorf("index %s is missing", physical)
	}
	if status != http.StatusOK {
		return fmt.Errorf("head index %s: status %d: %s", physical, status, raw)
	}
	if err := c.requireVersion(ctx, physical, version); err != nil {
		return err
	}
	if err := c.WaitReady(ctx, physical); err != nil {
		return err
	}
	current, found, err := c.aliasTarget(ctx)
	if err != nil {
		return err
	}
	actions := make([]map[string]any, 0, 2)
	if found && current != physical {
		actions = append(actions, map[string]any{
			"remove": map[string]string{"index": current, "alias": c.index},
		})
	}
	if !found || current != physical {
		actions = append(actions, map[string]any{
			"add": map[string]string{"index": physical, "alias": c.index},
		})
	}
	if len(actions) == 0 {
		return nil
	}
	payload, err := json.Marshal(map[string]any{"actions": actions})
	if err != nil {
		return err
	}
	status, raw, err = c.do(ctx, http.MethodPost, c.endpoint("/_aliases"), payload, "application/json")
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("switch alias %s: status %d: %s", c.index, status, raw)
	}
	return nil
}

// AliasTarget returns the physical index behind the alias.
func (c *Client) AliasTarget(ctx context.Context) (string, bool, error) {
	return c.aliasTarget(ctx)
}

// Refresh makes recent writes to the named index searchable.
func (c *Client) Refresh(ctx context.Context, index string) error {
	status, raw, err := c.do(ctx, http.MethodPost, c.endpoint("/"+url.PathEscape(index)+"/_refresh"), nil, "")
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("refresh %s: status %d: %s", index, status, raw)
	}
	return nil
}

// RefreshVersion refreshes the physical index of version.
func (c *Client) RefreshVersion(ctx context.Context, version int) error {
	return c.Refresh(ctx, schema.PhysicalIndexVersion(c.index, version))
}

// WaitReady refreshes index and waits until its health is yellow or green.
func (c *Client) WaitReady(ctx context.Context, index string) error {
	if err := c.Refresh(ctx, index); err != nil {
		return err
	}
	query := "wait_for_status=yellow&timeout=" + readyTimeout.String()
	status, raw, err := c.do(ctx, http.MethodGet, c.endpointQuery("/_cluster/health/"+url.PathEscape(index), query), nil, "")
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("health %s: status %d: %s", index, status, raw)
	}
	var parsed struct {
		Status   string `json:"status"`
		TimedOut bool   `json:"timed_out"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return fmt.Errorf("decode health %s: %w", index, err)
	}
	if parsed.TimedOut {
		return fmt.Errorf("index %s health timed out", index)
	}
	if parsed.Status != "yellow" && parsed.Status != "green" {
		return fmt.Errorf("index %s health %s", index, parsed.Status)
	}
	return nil
}

// ReadyAlias checks that the alias points at one ready physical index.
func (c *Client) ReadyAlias(ctx context.Context) error {
	target, found, err := c.aliasTarget(ctx)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("alias %s is missing", c.index)
	}
	return c.WaitReady(ctx, target)
}

func (c *Client) createPhysical(ctx context.Context, version int, withAlias bool) error {
	physical := schema.PhysicalIndexVersion(c.index, version)
	alias := ""
	if withAlias {
		alias = c.index
	}
	payload, err := json.Marshal(schema.CreateIndexBody(alias, version, c.embeddingModel, c.embeddingDims))
	if err != nil {
		return err
	}
	status, raw, err := c.do(ctx, http.MethodPut, c.endpoint("/"+url.PathEscape(physical)), payload, "application/json")
	if err != nil {
		return err
	}
	if status == http.StatusOK || status == http.StatusCreated {
		return nil
	}
	if status == http.StatusBadRequest && strings.Contains(raw, "resource_already_exists_exception") {
		if err := c.requireVersion(ctx, physical, version); err != nil {
			return err
		}
		if withAlias {
			return c.Switch(ctx, version)
		}
		return nil
	}
	return fmt.Errorf("create index %s: status %d: %s", physical, status, raw)
}

func (c *Client) aliasTarget(ctx context.Context) (string, bool, error) {
	status, raw, err := c.do(ctx, http.MethodGet, c.endpoint("/_alias/"+url.PathEscape(c.index)), nil, "")
	if err != nil {
		return "", false, err
	}
	if status == http.StatusNotFound {
		return "", false, nil
	}
	if status != http.StatusOK {
		return "", false, fmt.Errorf("alias %s: status %d: %s", c.index, status, raw)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return "", false, fmt.Errorf("decode alias %s: %w", c.index, err)
	}
	if len(parsed) != 1 {
		return "", false, fmt.Errorf("alias %s points at %d indexes", c.index, len(parsed))
	}
	for name := range parsed {
		return name, true, nil
	}
	return "", false, nil
}

func (c *Client) requireVersion(ctx context.Context, physical string, version int) error {
	status, raw, err := c.do(ctx, http.MethodGet, c.endpoint("/"+url.PathEscape(physical)), nil, "")
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("get index %s: status %d: %s", physical, status, raw)
	}
	var parsed map[string]struct {
		Mappings struct {
			Meta struct {
				SchemaVersion  int    `json:"schema_version"`
				EmbeddingModel string `json:"embedding_model"`
				EmbeddingDims  int    `json:"embedding_dims"`
			} `json:"_meta"`
		} `json:"mappings"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return fmt.Errorf("decode index %s: %w", physical, err)
	}
	meta := parsed[physical].Mappings.Meta
	if meta.SchemaVersion != version {
		return fmt.Errorf("index %s schema version %d, want %d", physical, meta.SchemaVersion, version)
	}
	if meta.EmbeddingDims != c.embeddingDims {
		return fmt.Errorf("index %s embedding dims %d, want %d", physical, meta.EmbeddingDims, c.embeddingDims)
	}
	if meta.EmbeddingModel != c.embeddingModel {
		return fmt.Errorf("index %s embedding model %q, want %q", physical, meta.EmbeddingModel, c.embeddingModel)
	}
	return nil
}

// BulkVersion indexes docs into the physical index of version.
func (c *Client) BulkVersion(ctx context.Context, version int, docs []Document) ([]Item, error) {
	return c.WithIndex(schema.PhysicalIndexVersion(c.index, version)).Bulk(ctx, docs)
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

// DeleteIndex removes the alias target and the current physical index.
// A missing index is not an error.
func (c *Client) DeleteIndex(ctx context.Context) error {
	target, found, err := c.aliasTarget(ctx)
	if err != nil {
		return err
	}
	if found {
		if err := c.deleteNamed(ctx, target); err != nil {
			return err
		}
	}
	if err := c.deleteNamed(ctx, schema.PhysicalIndex(c.index)); err != nil {
		return err
	}
	return c.deleteNamed(ctx, c.index)
}

// DeleteVersion removes the physical index for version.
func (c *Client) DeleteVersion(ctx context.Context, version int) error {
	return c.deleteNamed(ctx, schema.PhysicalIndexVersion(c.index, version))
}

// WithIndex returns a client that talks to name.
func (c *Client) WithIndex(name string) *Client {
	clone := *c
	clone.index = name
	return &clone
}

func (c *Client) deleteNamed(ctx context.Context, name string) error {
	status, raw, err := c.do(ctx, http.MethodDelete, c.endpoint("/"+url.PathEscape(name)), nil, "")
	if err != nil {
		return err
	}
	if status == http.StatusOK || status == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("delete index %s: status %d: %s", name, status, raw)
}

func (c *Client) endpoint(path string) string {
	return c.endpointQuery(path, "")
}

func (c *Client) endpointQuery(path, rawQuery string) string {
	u := *c.base
	basePath := strings.TrimRight(c.base.EscapedPath(), "/")
	u.Path = basePath + path
	u.RawQuery = rawQuery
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
