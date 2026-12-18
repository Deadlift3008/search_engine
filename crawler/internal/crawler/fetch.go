package crawler

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
)

// FetchWorker downloads URLs from the fetch topic and stores the raw HTML.
type FetchWorker struct {
	Fetcher    Fetcher
	Accept     func(rawURL string) (canonical string, ok bool)
	State      State
	Publisher  Publisher
	PagesTopic string
	Out        io.Writer
}

// Handle downloads one URL. A page that fails to download is logged and skipped.
// A database or queue error is returned so the message is retried.
func (w *FetchWorker) Handle(ctx context.Context, rawURL string) error {
	if w.Out == nil {
		w.Out = os.Stdout
	}
	depth, ok, err := w.State.Depth(ctx, rawURL)
	if err != nil {
		return err
	}
	if !ok {
		log.Printf("skip unknown %s", rawURL)
		return nil
	}

	if page, found, err := w.State.Load(ctx, rawURL); err != nil {
		return err
	} else if found {
		return w.publishUnparsed(ctx, rawURL, page)
	}

	body, finalURL, status, err := w.Fetcher.Fetch(ctx, rawURL)
	if err != nil {
		log.Printf("fetch %s: %v", rawURL, err)
		return nil
	}
	if body == nil {
		log.Printf("fetch %s: empty response body", rawURL)
		return nil
	}
	defer func() { _ = body.Close() }()

	data, err := readLimited(body, maxBodyBytes)
	if err != nil {
		log.Printf("fetch %s: %v", rawURL, err)
		return nil
	}
	canonical, ok := w.Accept(finalURL)
	if !ok {
		log.Printf("reject %s", finalURL)
		return nil
	}

	inserted, err := w.State.SaveRaw(ctx, canonical, string(data), status, depth)
	if err != nil {
		return err
	}
	if inserted {
		log.Printf("fetched %s status=%d depth=%d", canonical, status, depth)
		if _, err := fmt.Fprintln(w.Out, canonical); err != nil {
			return err
		}
	}
	saved, found, err := w.State.Load(ctx, canonical)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("saved page %q was not found", canonical)
	}
	return w.publishUnparsed(ctx, canonical, saved)
}

func (w *FetchWorker) publishUnparsed(ctx context.Context, rawURL string, page PageRecord) error {
	if page.Parsed {
		log.Printf("skip stored %s", rawURL)
		return nil
	}
	return w.Publisher.Publish(ctx, w.PagesTopic, rawURL)
}
