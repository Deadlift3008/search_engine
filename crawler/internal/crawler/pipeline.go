// Package crawler fetches pages and parses stored HTML for a crawl distributed through a URL queue.
package crawler

import (
	"context"
	"fmt"
	"io"
)

const maxBodyBytes = 8 << 20

// Fetcher downloads one page. finalURL is the URL after redirects.
// status is the HTTP status code of a successful response.
type Fetcher interface {
	Fetch(ctx context.Context, rawURL string) (body io.ReadCloser, finalURL string, status int, err error)
}

// LinkExtractor pulls the next pages out of a document and decides which URLs are in scope.
type LinkExtractor interface {
	Extract(pageURL string, r io.Reader) ([]string, error)
	Accept(rawURL string) (canonical string, ok bool)
	Title(r io.Reader) (string, error)
}

// PageRecord is one stored HTML document plus the crawl limits needed to parse it.
type PageRecord struct {
	HTML     string
	Depth    int
	Parsed   bool
	MaxDepth int
}

// State is the shared frontier and page store.
type State interface {
	Exists(ctx context.Context, rawURL string) (bool, error)
	Depth(ctx context.Context, rawURL string) (int, bool, error)
	SaveRaw(ctx context.Context, rawURL, html string, status, depth int) (bool, error)
	Load(ctx context.Context, rawURL string) (PageRecord, bool, error)
	FinishParse(ctx context.Context, rawURL, title string, links []string) ([]string, error)
	Unpublished(ctx context.Context) ([]string, error)
	MarkPublished(ctx context.Context, rawURL string) error
	EnsureState(ctx context.Context, maxDepth, maxPages int) error
	EnqueueSeed(ctx context.Context, rawURL string) (bool, error)
}

// Publisher sends a URL to a topic.
type Publisher interface {
	Publish(ctx context.Context, topic, rawURL string) error
}

// PublishUnpublished sends every frontier URL that has not been queued yet.
func PublishUnpublished(ctx context.Context, state State, publisher Publisher, topic string) error {
	urls, err := state.Unpublished(ctx)
	if err != nil {
		return err
	}
	for _, rawURL := range urls {
		if err := publisher.Publish(ctx, topic, rawURL); err != nil {
			return err
		}
		if err := state.MarkPublished(ctx, rawURL); err != nil {
			return err
		}
	}
	return nil
}

func readLimited(r io.Reader, limit int) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("response body exceeds %d bytes", limit)
	}
	return data, nil
}
