// Package crawlerapi calls the crawler HTTP API that hands out pages.
package crawlerapi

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

// Page is one page from POST /v1/pages/deliver or POST /v1/pages/export.
type Page struct {
	ID      int64  `json:"id"`
	URL     string `json:"url"`
	HTML    string `json:"html"`
	Attempt int    `json:"attempt"`
}

// Ref is the id and attempt sent to ack or fail.
type Ref struct {
	ID      int64 `json:"id"`
	Attempt int   `json:"attempt"`
}

// Client talks to one crawler API base URL.
type Client struct {
	base *url.URL
	http *http.Client
}

// New returns a client for rawURL.
func New(rawURL string) (*Client, error) {
	return NewWithHTTPClient(rawURL, &http.Client{Timeout: defaultTimeout})
}

// NewWithHTTPClient returns a client that uses httpClient.
func NewWithHTTPClient(rawURL string, httpClient *http.Client) (*Client, error) {
	if httpClient == nil {
		return nil, fmt.Errorf("nil http client")
	}
	base, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse crawler api url: %w", err)
	}
	if (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return nil, fmt.Errorf("crawler api url %q is not absolute", rawURL)
	}
	return &Client{base: base, http: httpClient}, nil
}

// Export asks for stored pages with id greater than afterID.
func (c *Client) Export(ctx context.Context, afterID int64, limit int) ([]Page, error) {
	var payload struct {
		Pages []Page `json:"pages"`
	}
	body := map[string]any{"limit": limit, "after_id": afterID}
	if err := c.post(ctx, "/v1/pages/export", body, &payload); err != nil {
		return nil, err
	}
	return payload.Pages, nil
}

// Deliver asks for up to limit pages.
func (c *Client) Deliver(ctx context.Context, limit int) ([]Page, error) {
	var payload struct {
		Pages []Page `json:"pages"`
	}
	if err := c.post(ctx, "/v1/pages/deliver", map[string]int{"limit": limit}, &payload); err != nil {
		return nil, err
	}
	return payload.Pages, nil
}

// Ack confirms that these attempts were accepted.
func (c *Client) Ack(ctx context.Context, refs []Ref) error {
	if len(refs) == 0 {
		return nil
	}
	return c.post(ctx, "/v1/pages/ack", map[string]any{"pages": refs}, nil)
}

// Fail reports that these attempts were not accepted.
func (c *Client) Fail(ctx context.Context, refs []Ref) error {
	if len(refs) == 0 {
		return nil
	}
	return c.post(ctx, "/v1/pages/fail", map[string]any{"pages": refs}, nil)
}

func (c *Client) post(ctx context.Context, path string, body any, dest any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	endpoint := *c.base
	endpoint.Path = strings.TrimRight(c.base.EscapedPath(), "/") + path
	endpoint.RawQuery = ""
	endpoint.Fragment = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: status %d: %s", path, resp.StatusCode, raw)
	}
	if dest == nil {
		return nil
	}
	if err := json.Unmarshal(raw, dest); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
