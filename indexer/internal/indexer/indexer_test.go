package indexer

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRunIndexesAndRetriesPartialFailure(t *testing.T) {
	store := &fakeStore{
		pages: []Page{
			{ID: 1, URL: "https://example.test/a", HTML: "<title>Alpha</title><p>one</p>"},
			{ID: 2, URL: "https://example.test/b", HTML: "<title>Beta</title><p>two</p>"},
		},
		marked: make(chan struct{}),
	}
	index := &fakeIndex{fail: map[int64]string{2: "bad mapping"}}
	svc := &Service{
		Store:        store,
		Index:        index,
		Workers:      1,
		BatchSize:    10,
		PollInterval: time.Hour,
		Lease:        time.Minute,
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- svc.Run(ctx)
	}()

	select {
	case <-store.marked:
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
	if index.docs[0].Title != "Alpha" || index.docs[0].Body != "Alpha one" {
		t.Fatalf("doc = %+v", index.docs[0])
	}
	if len(store.indexed) != 1 || store.indexed[0] != 1 {
		t.Fatalf("indexed = %v", store.indexed)
	}
	if len(store.failed) != 1 || store.failed[0] != 2 {
		t.Fatalf("failed = %v", store.failed)
	}
}

func TestRunStopsOnCancelWhileIdle(t *testing.T) {
	svc := &Service{
		Store:        &fakeStore{},
		Index:        &fakeIndex{},
		Workers:      1,
		BatchSize:    1,
		PollInterval: time.Hour,
		Lease:        time.Minute,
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

func TestRunReturnsClaimError(t *testing.T) {
	svc := &Service{
		Store:        &fakeStore{claimErr: errClaim},
		Index:        &fakeIndex{},
		Workers:      1,
		BatchSize:    1,
		PollInterval: time.Hour,
		Lease:        time.Minute,
	}
	err := svc.Run(context.Background())
	if !errors.Is(err, errClaim) {
		t.Fatalf("err = %v", err)
	}
}

var errClaim = errors.New("db down")

type fakeStore struct {
	pages    []Page
	claimErr error
	indexed  []int64
	failed   []int64
	marked   chan struct{}
}

func (f *fakeStore) Claim(context.Context, int, time.Duration) ([]Page, error) {
	if f.claimErr != nil {
		return nil, f.claimErr
	}
	pages := f.pages
	f.pages = nil
	return pages, nil
}

func (f *fakeStore) MarkIndexed(_ context.Context, ids []int64) error {
	f.indexed = append(f.indexed, ids...)
	return nil
}

func (f *fakeStore) MarkFailed(_ context.Context, ids []int64) error {
	f.failed = append(f.failed, ids...)
	if f.marked != nil {
		select {
		case <-f.marked:
		default:
			close(f.marked)
		}
	}
	return nil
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
