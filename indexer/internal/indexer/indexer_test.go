package indexer

import (
	"context"
	"sync"
	"testing"
	"time"

	"search_engine/indexer/internal/schema"
)

func TestNextDelayCapsAndResets(t *testing.T) {
	base := 200 * time.Millisecond
	ceiling := 30 * time.Second

	low := nextDelay(base, ceiling, base, func(int64) int64 { return 0 })
	if low != base {
		t.Fatalf("low = %s", low)
	}
	high := nextDelay(base, ceiling, 20*time.Second, func(n int64) int64 { return n })
	if high != ceiling {
		t.Fatalf("high = %s, want ceiling", high)
	}
	reset := nextDelay(base, ceiling, base, func(n int64) int64 { return n / 2 })
	if reset < base || reset > 3*base {
		t.Fatalf("reset delay = %s", reset)
	}
}

func TestRunIndexesAndRetriesPartialFailure(t *testing.T) {
	source := &fakeSource{
		pages: []Page{
			{ID: 1, URL: "https://example.test/a", HTML: "<title>Alpha</title><h1>Head</h1><p>one</p><div class=\"ambox\">Notice</div>", Attempt: 1},
			{ID: 2, URL: "https://example.test/b", HTML: "<title>Beta</title><p>two</p>", Attempt: 1},
		},
		marked: make(chan struct{}),
	}
	index := &fakeIndex{fail: map[int64]string{2: "bad mapping"}}
	svc := &Service{
		Source:      source,
		Index:       index,
		Workers:     1,
		BatchSize:   10,
		BackoffBase: time.Hour,
		BackoffMax:  2 * time.Hour,
		Sleep: func(ctx context.Context, _ time.Duration) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
				return nil
			}
		},
		Rand:          func(int64) int64 { return 0 },
		Embedder:      fakeEmbedder{},
		EmbeddingDims: schema.DefaultEmbeddingDims,
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- svc.Run(ctx)
	}()

	select {
	case <-source.marked:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the batch")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	if len(index.docs) != 2 {
		t.Fatalf("bulk docs = %d", len(index.docs))
	}
	if index.docs[0].Title != "Alpha" || index.docs[0].Body != "Alpha Head one" {
		t.Fatalf("doc = %+v", index.docs[0])
	}
	if len(index.docs[0].H1) != 1 || index.docs[0].H1[0] != "Head" {
		t.Fatalf("h1 = %#v", index.docs[0].H1)
	}
	if index.docs[0].Service != "Notice" {
		t.Fatalf("service = %q", index.docs[0].Service)
	}
	source.mu.Lock()
	defer source.mu.Unlock()
	if len(source.acked) != 1 || source.acked[0].ID != 1 || source.acked[0].Attempt != 1 {
		t.Fatalf("acked = %+v", source.acked)
	}
	if len(source.failed) != 1 || source.failed[0].ID != 2 {
		t.Fatalf("failed = %+v", source.failed)
	}
}

func TestRunStopsOnCancelWhileIdle(t *testing.T) {
	svc := &Service{
		Source:      &fakeSource{},
		Index:       &fakeIndex{},
		Workers:     1,
		BatchSize:   1,
		BackoffBase: time.Hour,
		BackoffMax:  2 * time.Hour,
		Sleep: func(ctx context.Context, _ time.Duration) error {
			<-ctx.Done()
			return ctx.Err()
		},
		Embedder:      fakeEmbedder{},
		EmbeddingDims: schema.DefaultEmbeddingDims,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- svc.Run(ctx)
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func TestRunRetriesDeliverError(t *testing.T) {
	source := &fakeSource{deliverErr: errDeliver}
	svc := &Service{
		Source:      source,
		Index:       &fakeIndex{},
		Workers:     1,
		BatchSize:   1,
		BackoffBase: time.Millisecond,
		BackoffMax:  time.Millisecond,
		Sleep: func(ctx context.Context, _ time.Duration) error {
			timer := time.NewTimer(time.Millisecond)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return nil
			}
		},
		Rand:          func(int64) int64 { return 0 },
		Embedder:      fakeEmbedder{},
		EmbeddingDims: schema.DefaultEmbeddingDims,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- svc.Run(ctx)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		source.mu.Lock()
		n := source.calls
		source.mu.Unlock()
		if n >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("deliver was not retried")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

var errDeliver = errorsDeliver{}

type errorsDeliver struct{}

func (errorsDeliver) Error() string { return "crawler unavailable" }

type fakeSource struct {
	mu         sync.Mutex
	pages      []Page
	deliverErr error
	acked      []Ack
	failed     []Ack
	marked     chan struct{}
	calls      int
}

func (f *fakeSource) Deliver(context.Context, int) ([]Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.deliverErr != nil {
		return nil, f.deliverErr
	}
	pages := f.pages
	f.pages = nil
	return pages, nil
}

func (f *fakeSource) Ack(_ context.Context, pages []Ack) error {
	f.mu.Lock()
	f.acked = append(f.acked, pages...)
	f.mu.Unlock()
	return nil
}

func (f *fakeSource) Fail(_ context.Context, pages []Ack) error {
	f.mu.Lock()
	f.failed = append(f.failed, pages...)
	f.mu.Unlock()
	f.signal()
	return nil
}

func (f *fakeSource) signal() {
	if f.marked == nil {
		return
	}
	select {
	case <-f.marked:
	default:
		close(f.marked)
	}
}

type fakeEmbedder struct{}

func (fakeEmbedder) Embed(context.Context, string) ([]float32, error) {
	vector := make([]float32, schema.DefaultEmbeddingDims)
	vector[0] = 1
	return vector, nil
}

type fakeIndex struct {
	docs []Document
	fail map[int64]string
}

func (f *fakeIndex) EnsureIndex(context.Context) error {
	return nil
}

func (f *fakeIndex) Bulk(_ context.Context, docs []Document) ([]BulkResult, error) {
	f.docs = append(f.docs, docs...)
	out := make([]BulkResult, len(docs))
	for i, doc := range docs {
		if reason, ok := f.fail[doc.ID]; ok {
			out[i] = BulkResult{ID: doc.ID, Reason: reason}
			continue
		}
		out[i] = BulkResult{ID: doc.ID, OK: true}
	}
	return out, nil
}
