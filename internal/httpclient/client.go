// Package httpclient fetches HTML pages. It does not know which sites are in scope.
package httpclient

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
)

const (
	// UserAgent identifies this crawler. Wikipedia rejects the default Go agent.
	UserAgent = "SearchEngineBot/0.1 (educational crawler)"

	requestTimeout = 15 * time.Second
)

// Client is an HTTP fetcher.
type Client struct {
	http *http.Client
}

// New returns a client with a 15 second timeout.
func New() *Client {
	return NewWithHTTPClient(&http.Client{Timeout: requestTimeout})
}

// NewWithHTTPClient uses the given client. A nil client gets the same defaults as New.
// Tests pass a client whose transport redirects source hosts to a local server.
func NewWithHTTPClient(h *http.Client) *Client {
	if h == nil {
		h = &http.Client{Timeout: requestTimeout}
	}
	return &Client{http: h}
}

// Fetch performs a GET and returns the response body, the final URL after redirects,
// and the HTTP status code. The caller must close the body.
// Non-2xx responses and non-HTML content types are errors.
func (c *Client) Fetch(ctx context.Context, rawURL string) (io.ReadCloser, string, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", 0, err
	}
	req.Header.Set("User-Agent", UserAgent)

	resp, err := c.http.Do(req)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, "", 0, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		status := resp.StatusCode
		discard(resp)
		return nil, "", status, fmt.Errorf("unexpected status %d", status)
	}

	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "text/html") {
		got := resp.Header.Get("Content-Type")
		discard(resp)
		return nil, "", resp.StatusCode, fmt.Errorf("unsupported content type %q", got)
	}

	final := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		final = resp.Request.URL.String()
	}
	return resp.Body, final, resp.StatusCode, nil
}

func discard(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8<<10))
	_ = resp.Body.Close()
}
