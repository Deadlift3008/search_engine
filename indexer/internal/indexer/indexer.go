// Package indexer claims stored pages and writes them to Elasticsearch.
package indexer

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"search_engine/indexer/internal/extract"
)

// Page is one row taken from PostgreSQL.
type Page struct {
	ID   int64
	URL  string
	HTML string
}

// Document is the JSON object sent to Elasticsearch.
type Document struct {
	ID    int64
	URL   string
	Title string
	Body  string
}

// BulkResult is the outcome of one document in a bulk request.
type BulkResult struct {
	ID     int64
	OK     bool
	Reason string
}

// Store claims pages and records whether indexing succeeded.
type Store interface {
	Claim(ctx context.Context, batch int, lease time.Duration) ([]Page, error)
	MarkIndexed(ctx context.Context, ids []int64) error
	MarkFailed(ctx context.Context, ids []int64) error
}

// Index creates the search index and accepts bulk documents.
type Index interface {
	EnsureIndex(ctx context.Context) error
	Bulk(ctx context.Context, docs []Document) ([]BulkResult, error)
}

// Indexer runs until the context is cancelled.
type Indexer interface {
	Run(ctx context.Context) error
}

// Service is the indexing pipeline.
type Service struct {
	Store        Store
	Index        Index
	Workers      int
	BatchSize    int
	PollInterval time.Duration
	Lease        time.Duration
}

var _ Indexer = (*Service)(nil)

// Run creates the index, starts workers, and returns when ctx is cancelled.
// An empty claim waits for PollInterval so the process stays up while pages arrive.
// Cancellation finishes the batch already taken.
func (s *Service) Run(ctx context.Context) error {
	if s.Store == nil || s.Index == nil {
		return errors.New("indexer store and index are required")
	}
	if s.Workers < 1 || s.BatchSize < 1 || s.PollInterval <= 0 || s.Lease <= 0 {
		return errors.New("indexer settings must be positive")
	}
	if err := s.Index.EnsureIndex(ctx); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	errCh := make(chan error, s.Workers)
	for range s.Workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.loop(ctx); err != nil {
				errCh <- err
				cancel()
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) loop(ctx context.Context) error {
	for {
		if ctx.Err() != nil {
			return nil
		}
		pages, err := s.Store.Claim(ctx, s.BatchSize, s.Lease)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if len(pages) == 0 {
			if err := wait(ctx, s.PollInterval); err != nil {
				return nil
			}
			continue
		}
		if err := s.indexBatch(ctx, pages); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
}

func (s *Service) indexBatch(ctx context.Context, pages []Page) error {
	docs := make([]Document, 0, len(pages))
	failed := make([]int64, 0)
	for _, page := range pages {
		title, body, err := extract.Document(strings.NewReader(page.HTML))
		if err != nil {
			log.Printf("extract %s: %v", page.URL, err)
			failed = append(failed, page.ID)
			continue
		}
		docs = append(docs, Document{ID: page.ID, URL: page.URL, Title: title, Body: body})
	}

	indexed := make([]int64, 0, len(docs))
	if len(docs) > 0 {
		results, err := s.Index.Bulk(ctx, docs)
		if err != nil {
			log.Printf("bulk: %v", err)
			for _, doc := range docs {
				failed = append(failed, doc.ID)
			}
		} else {
			for _, result := range results {
				if result.OK {
					indexed = append(indexed, result.ID)
					continue
				}
				log.Printf("index %d: %s", result.ID, result.Reason)
				failed = append(failed, result.ID)
			}
		}
	}

	markCtx := ctx
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		markCtx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
	}
	if err := s.Store.MarkIndexed(markCtx, indexed); err != nil {
		return err
	}
	return s.Store.MarkFailed(markCtx, failed)
}

func wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
