// Package workerpool runs a fixed number of workers over a stream of jobs.
package workerpool

import (
	"context"
	"errors"
	"sync"
)

// errClosed is returned by Submit after Close.
var errClosed = errors.New("worker pool closed")

// Pool executes jobs of type T on a fixed set of goroutines.
type Pool[T any] struct {
	workers int
	jobs    chan T

	mu     sync.Mutex
	closed bool
	ctx    context.Context

	startOnce sync.Once
	closeOnce sync.Once
	wg        sync.WaitGroup
}

// New returns a pool with workers goroutines. Counts below 1 become 1.
// The job queue is buffered with one slot per worker.
func New[T any](workers int) *Pool[T] {
	if workers < 1 {
		workers = 1
	}
	return &Pool[T]{
		workers: workers,
		jobs:    make(chan T, workers),
		ctx:     context.Background(),
	}
}

// Start launches the workers. handler is called for each job.
// A cancelled ctx stops workers from taking further jobs.
// Later calls do nothing.
func (p *Pool[T]) Start(ctx context.Context, handler func(context.Context, T)) {
	p.startOnce.Do(func() {
		if ctx == nil {
			ctx = context.Background()
		}
		p.mu.Lock()
		p.ctx = ctx
		p.mu.Unlock()

		p.wg.Add(p.workers)
		for i := 0; i < p.workers; i++ {
			go p.worker(ctx, handler)
		}
	})
}

// Jobs is the queue workers read. Close closes it.
// The crawler selects on this channel so it can receive results at the same time.
// Do not send on it concurrently with Close.
func (p *Pool[T]) Jobs() chan<- T {
	return p.jobs
}

// Submit blocks until the job is queued, ctx is done, or the pool is closed.
func (p *Pool[T]) Submit(ctx context.Context, job T) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errClosed
	}
	if err := p.ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.ctx.Done():
		return p.ctx.Err()
	case p.jobs <- job:
		return nil
	}
}

// Close stops new submissions, waits for workers to finish their current jobs,
// and drains jobs already in the queue.
func (p *Pool[T]) Close() error {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		close(p.jobs)
		p.mu.Unlock()
		p.wg.Wait()
	})
	return nil
}

func (p *Pool[T]) worker(ctx context.Context, handler func(context.Context, T)) {
	defer p.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case job, ok := <-p.jobs:
			if !ok {
				return
			}
			handler(ctx, job)
		}
	}
}
