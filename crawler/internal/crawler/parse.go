package crawler

import (
	"context"
	"log"
	"strings"
)

// ParseWorker reads stored HTML, writes the title, and schedules discovered links.
type ParseWorker struct {
	Extractor LinkExtractor
	State     State
	Publisher Publisher
	URLsTopic string
}

// Handle parses one stored page. A parse error is logged, the page is marked parsed,
// and its links are not followed. A database or queue error is returned.
func (w *ParseWorker) Handle(ctx context.Context, rawURL string) error {
	page, found, err := w.State.Load(ctx, rawURL)
	if err != nil {
		return err
	}
	if found && !page.Parsed {
		title, links, err := w.extract(page, rawURL)
		if err != nil {
			log.Printf("parse %s: %v", rawURL, err)
			links = nil
		}
		scheduled, err := w.State.FinishParse(ctx, rawURL, title, links)
		if err != nil {
			return err
		}
		log.Printf("parsed %s title=%q scheduled=%d", rawURL, title, len(scheduled))
	}
	return PublishUnpublished(ctx, w.State, w.Publisher, w.URLsTopic)
}

func (w *ParseWorker) extract(page PageRecord, rawURL string) (string, []string, error) {
	title, err := w.Extractor.Title(strings.NewReader(page.HTML))
	if err != nil {
		return "", nil, err
	}
	if page.Depth >= page.MaxDepth {
		return title, nil, nil
	}
	links, err := w.Extractor.Extract(rawURL, strings.NewReader(page.HTML))
	if err != nil {
		return title, nil, err
	}
	return title, links, nil
}
