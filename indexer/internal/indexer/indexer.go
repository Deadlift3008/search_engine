// Package indexer receives pages from the crawler API and writes them to Elasticsearch.
package indexer

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"math/big"
	"strings"
	"sync"
	"time"

	"search_engine/indexer/internal/extract"
)

// Page is one page handed out by the crawler.
type Page struct {
	ID      int64
	URL     string
	HTML    string
	Attempt int
}

// Ack identifies one leased page by the attempt the crawler returned.
type Ack struct {
	ID      int64
	Attempt int
}

// EmbeddingDims is the width of an all-MiniLM-L6-v2 vector.
const EmbeddingDims = 384

// Document is the JSON object sent to Elasticsearch.
type Document struct {
	ID        int64
	URL       string
	Title     string
	Body      string
	Embedding []float32
}

// Embedder turns page text into a vector.
type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}

// BulkResult is the outcome of one document in a bulk request.
type BulkResult struct {
	ID     int64
	OK     bool
	Reason string
}

// Source takes pages from the crawler and reports the outcome.
type Source interface {
	Deliver(ctx context.Context, limit int) ([]Page, error)
	Ack(ctx context.Context, pages []Ack) error
	Fail(ctx context.Context, pages []Ack) error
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
	Source      Source
	Index       Index
	Workers     int
	BatchSize   int
	BackoffBase time.Duration
	BackoffMax  time.Duration
	// Sleep waits for the backoff delay. Tests replace it. Nil uses a timer.
	Sleep func(ctx context.Context, d time.Duration) error
	// Rand returns a value in [0, n). Nil uses crypto/rand.
	Rand func(n int64) int64
	// Embedder computes the vector stored next to the page text.
	Embedder Embedder
}

var _ Indexer = (*Service)(nil)

// Run creates the index, starts workers, and returns when ctx is cancelled.
// An empty deliver or a transport error waits with decorrelated jitter.
// Cancellation finishes the batch already taken.
func (s *Service) Run(ctx context.Context) error {
	if s.Source == nil || s.Index == nil || s.Embedder == nil {
		return errors.New("indexer source, index, and embedder are required")
	}
	if s.Workers < 1 || s.BatchSize < 1 || s.BackoffBase <= 0 || s.BackoffMax < s.BackoffBase {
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
	delay := s.BackoffBase
	if err := s.sleep(ctx, time.Duration(s.rand(int64(s.BackoffBase)))); err != nil {
		return nil
	}
	for {
		if ctx.Err() != nil {
			return nil
		}
		pages, err := s.Source.Deliver(ctx, s.BatchSize)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			log.Printf("deliver: %v", err)
			delay = nextDelay(s.BackoffBase, s.BackoffMax, delay, s.rand)
			if err := s.sleep(ctx, delay); err != nil {
				return nil
			}
			continue
		}
		if len(pages) == 0 {
			delay = nextDelay(s.BackoffBase, s.BackoffMax, delay, s.rand)
			if delay >= time.Second {
				log.Printf("no pages, retry in %s", delay.Truncate(time.Millisecond))
			}
			if err := s.sleep(ctx, delay); err != nil {
				return nil
			}
			continue
		}
		delay = s.BackoffBase
		if err := s.indexBatch(ctx, pages); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
}

func (s *Service) indexBatch(ctx context.Context, pages []Page) error {
	attempts := make(map[int64]int, len(pages))
	docs := make([]Document, 0, len(pages))
	failed := make([]Ack, 0)
	for _, page := range pages {
		attempts[page.ID] = page.Attempt
		title, body, err := extract.Document(strings.NewReader(page.HTML))
		if err != nil {
			log.Printf("extract %s: %v", page.URL, err)
			failed = append(failed, Ack{ID: page.ID, Attempt: page.Attempt})
			continue
		}
		vector, err := s.Embedder.Embed(ctx, strings.TrimSpace(title+"\n"+body))
		if err != nil {
			log.Printf("embed %s: %v", page.URL, err)
			failed = append(failed, Ack{ID: page.ID, Attempt: page.Attempt})
			continue
		}
		if len(vector) != EmbeddingDims {
			log.Printf("embed %s: got %d dimensions", page.URL, len(vector))
			failed = append(failed, Ack{ID: page.ID, Attempt: page.Attempt})
			continue
		}
		docs = append(docs, Document{
			ID: page.ID, URL: page.URL, Title: title, Body: body, Embedding: vector,
		})
	}

	acked := make([]Ack, 0, len(docs))
	if len(docs) > 0 {
		results, err := s.Index.Bulk(ctx, docs)
		if err != nil {
			log.Printf("bulk: %v", err)
			for _, doc := range docs {
				failed = append(failed, Ack{ID: doc.ID, Attempt: attempts[doc.ID]})
			}
		} else {
			byID := make(map[int64]string, len(docs))
			for _, doc := range docs {
				byID[doc.ID] = doc.URL
			}
			for _, result := range results {
				ack := Ack{ID: result.ID, Attempt: attempts[result.ID]}
				if result.OK {
					acked = append(acked, ack)
					log.Printf("indexed %s", byID[result.ID])
					continue
				}
				log.Printf("index %s: %s", byID[result.ID], result.Reason)
				failed = append(failed, ack)
			}
		}
	}

	markCtx := ctx
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		markCtx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
	}
	if err := s.Source.Ack(markCtx, acked); err != nil {
		return err
	}
	return s.Source.Fail(markCtx, failed)
}

func (s *Service) sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	if s.Sleep != nil {
		return s.Sleep(ctx, d)
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (s *Service) rand(n int64) int64 {
	if n <= 0 {
		return 0
	}
	if s.Rand != nil {
		return s.Rand(n)
	}
	value, err := rand.Int(rand.Reader, big.NewInt(n))
	if err != nil {
		return 0
	}
	return value.Int64()
}

// nextDelay is decorrelated jitter: uniform between base and three times the previous delay, capped at max.
func nextDelay(base, ceiling, prev time.Duration, rnd func(int64) int64) time.Duration {
	low := base
	high := prev * 3
	if high < low {
		high = low
	}
	span := int64(high - low)
	delay := low
	if span > 0 {
		delay += time.Duration(rnd(span + 1))
	}
	if delay > ceiling {
		return ceiling
	}
	return delay
}
