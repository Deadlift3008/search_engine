package workerpool

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestPoolRunsAllJobs(t *testing.T) {
	pool := New[int](4)
	var n atomic.Int32
	pool.Start(context.Background(), func(context.Context, int) {
		n.Add(1)
	})

	const total = 20
	for i := 0; i < total; i++ {
		if err := pool.Submit(context.Background(), i); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
	if got := n.Load(); got != total {
		t.Fatalf("ran %d jobs, want %d", got, total)
	}
}

func TestPoolLimitsParallelism(t *testing.T) {
	const workers = 3
	pool := New[int](workers)
	release := make(chan struct{})
	var current atomic.Int32
	var maxSeen atomic.Int32
	var started atomic.Int32

	pool.Start(context.Background(), func(context.Context, int) {
		n := current.Add(1)
		for {
			old := maxSeen.Load()
			if n <= old || maxSeen.CompareAndSwap(old, n) {
				break
			}
		}
		started.Add(1)
		<-release
		current.Add(-1)
	})

	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			errCh <- pool.Submit(context.Background(), i)
		}(i)
	}

	deadline := time.Now().Add(2 * time.Second)
	for started.Load() < int32(workers) {
		if time.Now().After(deadline) {
			t.Fatalf("started %d workers, want %d", started.Load(), workers)
		}
		time.Sleep(time.Millisecond)
	}
	if got := maxSeen.Load(); got != int32(workers) {
		t.Fatalf("max in flight = %d, want %d", got, workers)
	}

	for i := 0; i < workers; i++ {
		if err := <-errCh; err != nil {
			t.Fatal(err)
		}
	}
	close(release)
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestPoolCloseWaitsForHandler(t *testing.T) {
	pool := New[int](1)
	started := make(chan struct{})
	release := make(chan struct{})
	pool.Start(context.Background(), func(context.Context, int) {
		close(started)
		<-release
	})
	if err := pool.Submit(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	<-started

	finished := make(chan struct{})
	go func() {
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
		close(finished)
	}()

	select {
	case <-finished:
		t.Fatal("Close returned before the handler finished")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not return after the handler finished")
	}
}

func TestPoolContextCancelStopsSubmit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	pool := New[int](1)
	pool.Start(ctx, func(context.Context, int) {})
	defer func() {
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
	}()

	cancel()
	err := pool.Submit(context.Background(), 1)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Submit err = %v, want context.Canceled", err)
	}

	caller, stop := context.WithCancel(context.Background())
	stop()
	err = pool.Submit(caller, 2)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Submit err = %v, want context.Canceled", err)
	}
}

func TestPoolSubmitAfterClose(t *testing.T) {
	pool := New[int](1)
	pool.Start(context.Background(), func(context.Context, int) {})
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
	err := pool.Submit(context.Background(), 1)
	if !errors.Is(err, errClosed) {
		t.Fatalf("Submit err = %v, want closed", err)
	}
}
