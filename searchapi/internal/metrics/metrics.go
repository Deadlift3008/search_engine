// Package metrics counts search requests and records their latency.
package metrics

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Registry stores counters and latency samples for GET /search and GET /semantic.
type Registry struct {
	mu        sync.Mutex
	requests  map[string]int
	errors    map[string]map[int]int
	empty     map[string]int
	durations map[string][]time.Duration
}

// New returns an empty registry.
func New() *Registry {
	return &Registry{
		requests:  make(map[string]int),
		errors:    make(map[string]map[int]int),
		empty:     make(map[string]int),
		durations: make(map[string][]time.Duration),
	}
}

// Observe records one finished request.
func (r *Registry) Observe(endpoint string, status, hits int, took time.Duration) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests[endpoint]++
	r.durations[endpoint] = append(r.durations[endpoint], took)
	if status != http.StatusOK {
		if r.errors[endpoint] == nil {
			r.errors[endpoint] = make(map[int]int)
		}
		r.errors[endpoint][status]++
		return
	}
	if hits == 0 {
		r.empty[endpoint]++
	}
}

// Snapshot returns a text summary of the counters and latency.
func (r *Registry) Snapshot() string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	endpoints := make([]string, 0, len(r.requests))
	for endpoint := range r.requests {
		endpoints = append(endpoints, endpoint)
	}
	sort.Strings(endpoints)
	var b strings.Builder
	for _, endpoint := range endpoints {
		fmt.Fprintf(&b, "search_requests_total{endpoint=%q} %d\n", endpoint, r.requests[endpoint])
		codes := make([]int, 0, len(r.errors[endpoint]))
		for code := range r.errors[endpoint] {
			codes = append(codes, code)
		}
		sort.Ints(codes)
		for _, code := range codes {
			fmt.Fprintf(&b, "search_errors_total{endpoint=%q,code=%q} %d\n", endpoint, fmt.Sprintf("%d", code), r.errors[endpoint][code])
		}
		fmt.Fprintf(&b, "search_empty_total{endpoint=%q} %d\n", endpoint, r.empty[endpoint])
		samples := append([]time.Duration(nil), r.durations[endpoint]...)
		fmt.Fprintf(&b, "search_duration_ms_count{endpoint=%q} %d\n", endpoint, len(samples))
		fmt.Fprintf(&b, "search_duration_ms_sum{endpoint=%q} %.3f\n", endpoint, millisSum(samples))
		fmt.Fprintf(&b, "search_duration_ms_p50{endpoint=%q} %.3f\n", endpoint, millisPercentile(samples, 50))
		fmt.Fprintf(&b, "search_duration_ms_p95{endpoint=%q} %.3f\n", endpoint, millisPercentile(samples, 95))
	}
	return b.String()
}

// ServeHTTP writes the snapshot as plain text.
func (r *Registry) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(r.Snapshot()))
}

func millisSum(samples []time.Duration) float64 {
	var sum float64
	for _, sample := range samples {
		sum += float64(sample) / float64(time.Millisecond)
	}
	return sum
}

func millisPercentile(samples []time.Duration, p int) float64 {
	if len(samples) == 0 {
		return 0
	}
	ordered := append([]time.Duration(nil), samples...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	if p <= 0 {
		return float64(ordered[0]) / float64(time.Millisecond)
	}
	if p >= 100 {
		return float64(ordered[len(ordered)-1]) / float64(time.Millisecond)
	}
	rank := (p*len(ordered) + 99) / 100
	if rank < 1 {
		rank = 1
	}
	if rank > len(ordered) {
		rank = len(ordered)
	}
	return float64(ordered[rank-1]) / float64(time.Millisecond)
}
