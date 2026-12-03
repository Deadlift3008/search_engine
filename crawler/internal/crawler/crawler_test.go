package crawler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"search_engine/crawler/internal/httpclient"
	"search_engine/crawler/internal/parser"
	"search_engine/crawler/internal/source/wikipedia"
)

func TestCrawlBFSOrder(t *testing.T) {
	const (
		a = "https://example.test/a"
		b = "https://example.test/b"
		c = "https://example.test/c"
		d = "https://example.test/d"
		e = "https://example.test/e"
	)
	g := newGraph(map[string][]string{
		a: {b, c},
		b: {d},
		c: {e},
	})
	f := &fakeFetcher{}
	out, err := crawl(t, f, g, Options{MaxDepth: intPtr(2), MaxPages: 100, Workers: 1}, a)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{a, b, c, d, e}
	if !reflect.DeepEqual(outputLines(out), want) {
		t.Fatalf("printed %#v", outputLines(out))
	}
	if !reflect.DeepEqual(f.Calls(), want) {
		t.Fatalf("fetched %#v", f.Calls())
	}
	if !reflect.DeepEqual(g.Extracted(), []string{a, b, c}) {
		t.Fatalf("extracted %#v", g.Extracted())
	}
}

func TestCrawlMaxDepth(t *testing.T) {
	const (
		a = "https://example.test/a"
		b = "https://example.test/b"
		c = "https://example.test/c"
	)
	g := newGraph(map[string][]string{
		a: {b},
		b: {c},
	})
	f := &fakeFetcher{}
	out, err := crawl(t, f, g, Options{MaxDepth: intPtr(1), Workers: 1}, a)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(outputLines(out), []string{a, b}) {
		t.Fatalf("printed %#v", outputLines(out))
	}
	if !reflect.DeepEqual(f.Calls(), []string{a, b}) {
		t.Fatalf("fetched %#v", f.Calls())
	}
	if !reflect.DeepEqual(g.Extracted(), []string{a}) {
		t.Fatalf("extracted %#v", g.Extracted())
	}
}

func TestCrawlMaxPages(t *testing.T) {
	const (
		a = "https://example.test/a"
		b = "https://example.test/b"
		c = "https://example.test/c"
		d = "https://example.test/d"
	)
	g := newGraph(map[string][]string{
		a: {b, c},
		b: {d},
	})
	f := &fakeFetcher{}
	out, err := crawl(t, f, g, Options{MaxDepth: intPtr(5), MaxPages: 2, Workers: 1}, a)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(outputLines(out), []string{a, b}) {
		t.Fatalf("printed %#v", outputLines(out))
	}
	if !reflect.DeepEqual(f.Calls(), []string{a, b}) {
		t.Fatalf("fetched %#v", f.Calls())
	}
}

func TestCrawlDepthZero(t *testing.T) {
	const (
		a = "https://example.test/a"
		b = "https://example.test/b"
	)
	g := newGraph(map[string][]string{a: {b}})
	f := &fakeFetcher{}
	out, err := crawl(t, f, g, Options{MaxDepth: intPtr(0), Workers: 1}, a)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(outputLines(out), []string{a}) {
		t.Fatalf("printed %#v", outputLines(out))
	}
	if !reflect.DeepEqual(f.Calls(), []string{a}) {
		t.Fatalf("fetched %#v", f.Calls())
	}
	if len(g.Extracted()) != 0 {
		t.Fatalf("extracted %#v", g.Extracted())
	}
}

func TestCrawlDefaults(t *testing.T) {
	const (
		a = "https://example.test/a"
		b = "https://example.test/b"
		c = "https://example.test/c"
		d = "https://example.test/d"
	)
	g := newGraph(map[string][]string{
		a: {b},
		b: {c},
		c: {d},
	})
	f := &fakeFetcher{}
	out, err := crawl(t, f, g, Options{}, a)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(outputLines(out), []string{a, b, c}) {
		t.Fatalf("printed %#v", outputLines(out))
	}
}

func TestCrawlDedup(t *testing.T) {
	const (
		a = "https://example.test/a"
		b = "https://example.test/b"
		c = "https://example.test/c"
	)
	g := newGraph(map[string][]string{
		a: {a, b},
		b: {a, b, c},
		c: {a},
	})
	f := &fakeFetcher{}
	_, err := crawl(t, f, g, Options{MaxDepth: intPtr(5), MaxPages: 20, Workers: 4}, a)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{a: 1, b: 1, c: 1}
	if !reflect.DeepEqual(counts(f.Calls()), want) {
		t.Fatalf("fetched %#v", f.Calls())
	}
}

func TestCrawlContinuesAfterFetchError(t *testing.T) {
	const (
		a = "https://example.test/a"
		b = "https://example.test/b"
		c = "https://example.test/c"
	)
	g := newGraph(map[string][]string{a: {b, c}})
	f := &fakeFetcher{err: map[string]error{b: errors.New("down")}}
	out, err := crawl(t, f, g, Options{MaxDepth: intPtr(2), Workers: 1}, a)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(outputLines(out), []string{a, c}) {
		t.Fatalf("printed %#v", outputLines(out))
	}
	if !reflect.DeepEqual(f.Calls(), []string{a, b, c}) {
		t.Fatalf("fetched %#v", f.Calls())
	}
}

func TestCrawlMaxPagesCountsFailedFetch(t *testing.T) {
	const (
		a = "https://example.test/a"
		b = "https://example.test/b"
		c = "https://example.test/c"
	)
	g := newGraph(map[string][]string{a: {b, c}})
	f := &fakeFetcher{err: map[string]error{b: errors.New("down")}}
	out, err := crawl(t, f, g, Options{MaxDepth: intPtr(2), MaxPages: 2, Workers: 1}, a)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(outputLines(out), []string{a}) {
		t.Fatalf("printed %#v", outputLines(out))
	}
	if !reflect.DeepEqual(f.Calls(), []string{a, b}) {
		t.Fatalf("fetched %#v", f.Calls())
	}
}

func TestCrawlParseErrorStillPrints(t *testing.T) {
	const (
		a = "https://example.test/a"
		b = "https://example.test/b"
	)
	g := newGraph(map[string][]string{a: {b}})
	g.parseErr[a] = errors.New("bad html")
	f := &fakeFetcher{}
	out, err := crawl(t, f, g, Options{MaxDepth: intPtr(2), Workers: 1}, a)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(outputLines(out), []string{a}) {
		t.Fatalf("printed %#v", outputLines(out))
	}
	if !reflect.DeepEqual(f.Calls(), []string{a}) {
		t.Fatalf("fetched %#v", f.Calls())
	}
}

func TestCrawlRejectsBadSeed(t *testing.T) {
	f := &fakeFetcher{}
	g := newGraph(map[string][]string{})
	_, err := crawl(t, f, g, Options{Workers: 1}, "https://nope.example/x")
	if err == nil || !strings.Contains(err.Error(), "https://nope.example/x") {
		t.Fatalf("err = %v", err)
	}
	if len(f.Calls()) != 0 {
		t.Fatalf("fetched %#v", f.Calls())
	}
}

func TestCrawlRejectsNegativeOptions(t *testing.T) {
	f := &fakeFetcher{}
	g := newGraph(nil)
	neg := -1

	_, err := crawl(t, f, g, Options{MaxDepth: &neg}, "https://example.test/a")
	if err == nil || !strings.Contains(err.Error(), "depth") {
		t.Fatalf("depth err = %v", err)
	}
	_, err = crawl(t, f, g, Options{MaxPages: -5}, "https://example.test/a")
	if err == nil || !strings.Contains(err.Error(), "pages") {
		t.Fatalf("pages err = %v", err)
	}
	_, err = crawl(t, f, g, Options{Workers: -1}, "https://example.test/a")
	if err == nil || !strings.Contains(err.Error(), "workers") {
		t.Fatalf("workers err = %v", err)
	}
}

func TestCrawlRejectsFinalURL(t *testing.T) {
	const a = "https://example.test/a"
	g := newGraph(map[string][]string{a: {"https://example.test/b"}})
	f := &fakeFetcher{final: map[string]string{a: "https://evil.example/phish"}}
	out, err := crawl(t, f, g, Options{MaxDepth: intPtr(2), Workers: 1}, a)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "" {
		t.Fatalf("printed %q", out)
	}
	if !reflect.DeepEqual(f.Calls(), []string{a}) {
		t.Fatalf("fetched %#v", f.Calls())
	}
	if len(g.Extracted()) != 0 {
		t.Fatalf("extracted %#v", g.Extracted())
	}
}

func TestCrawlFollowsAcceptedRedirect(t *testing.T) {
	const (
		a = "https://example.test/a"
		b = "https://example.test/b"
		c = "https://example.test/c"
	)
	g := newGraph(map[string][]string{b: {c}})
	g.allow[a] = true
	f := &fakeFetcher{final: map[string]string{a: b}}
	out, err := crawl(t, f, g, Options{MaxDepth: intPtr(1), Workers: 1}, a)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(outputLines(out), []string{b, c}) {
		t.Fatalf("printed %#v", outputLines(out))
	}
	if !reflect.DeepEqual(f.Calls(), []string{a, c}) {
		t.Fatalf("fetched %#v", f.Calls())
	}
	if !reflect.DeepEqual(g.Extracted(), []string{b}) {
		t.Fatalf("extracted %#v", g.Extracted())
	}
}

func TestCrawlWikipediaArticlesOnTestServer(t *testing.T) {
	pages := map[string]string{
		"/wiki/Elasticsearch": `<html><body>
			<a href="/wiki/Go">Go</a>
			<a href="/wiki/File:Logo.svg">file</a>
			<a href="/wiki/Apache_Lucene?oldid=1">query</a>
			<a href="https://example.com/wiki/Nope">ext</a>
			<a href="/wiki/Apache_Lucene">Lucene</a>
			<a href="/wiki/Go#History">dup</a>
		</body></html>`,
		"/wiki/Go": `<html><body>
			<a href="/wiki/Rust">Rust</a>
			<a href="/wiki/Elasticsearch">back</a>
		</body></html>`,
		"/wiki/Apache_Lucene": `<html><body>
			<a href="/wiki/Elasticsearch">back</a>
		</body></html>`,
	}

	var mu sync.Mutex
	paths := map[string]int{}
	var userAgent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths[r.URL.Path]++
		userAgent = r.Header.Get("User-Agent")
		mu.Unlock()
		body, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()

	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		clone := req.Clone(req.Context())
		clone.URL.Scheme = target.Scheme
		clone.URL.Host = target.Host
		clone.Host = target.Host
		resp, err := http.DefaultTransport.RoundTrip(clone)
		if resp != nil {
			resp.Request = req
		}
		return resp, err
	})
	hc := &http.Client{Transport: transport, Timeout: 5 * time.Second}

	var out bytes.Buffer
	c := New(
		httpclient.NewWithHTTPClient(hc),
		parser.New(wikipedia.ArticleLink),
		Options{MaxDepth: intPtr(1), MaxPages: 10, Workers: 2, Out: &out},
	)
	if err := c.Crawl(wikipedia.SeedURL); err != nil {
		t.Fatal(err)
	}

	lines := outputLines(out.String())
	if len(lines) == 0 || lines[0] != wikipedia.SeedURL {
		t.Fatalf("printed %#v", lines)
	}
	wantPrinted := map[string]int{
		"https://en.wikipedia.org/wiki/Elasticsearch": 1,
		"https://en.wikipedia.org/wiki/Go":            1,
		"https://en.wikipedia.org/wiki/Apache_Lucene": 1,
	}
	if !reflect.DeepEqual(counts(lines), wantPrinted) {
		t.Fatalf("printed %#v", lines)
	}

	mu.Lock()
	defer mu.Unlock()
	wantPaths := map[string]int{
		"/wiki/Elasticsearch": 1,
		"/wiki/Go":            1,
		"/wiki/Apache_Lucene": 1,
	}
	if !reflect.DeepEqual(paths, wantPaths) {
		t.Fatalf("paths %#v", paths)
	}
	if userAgent != httpclient.UserAgent {
		t.Fatalf("User-Agent = %q", userAgent)
	}
}

func TestCrawlSkipsStoredURL(t *testing.T) {
	const (
		a = "https://example.test/a"
		b = "https://example.test/b"
		c = "https://example.test/c"
	)
	g := newGraph(map[string][]string{a: {b, c}})
	f := &fakeFetcher{}
	store := newFakeStore(b)
	out, err := crawl(t, f, g, Options{MaxDepth: intPtr(2), MaxPages: 2, Workers: 1, Store: store}, a)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(outputLines(out), []string{a, c}) {
		t.Fatalf("printed %#v", outputLines(out))
	}
	if !reflect.DeepEqual(f.Calls(), []string{a, c}) {
		t.Fatalf("fetched %#v", f.Calls())
	}
	if saved := store.SavedURLs(); !reflect.DeepEqual(saved, []string{a, c}) {
		t.Fatalf("saved %#v", saved)
	}
}

func TestCrawlSavesSuccessfulPage(t *testing.T) {
	const a = "https://example.test/a"
	const body = "<html><title>Hi</title><body>page</body></html>"
	g := newGraph(map[string][]string{a: {"https://example.test/b"}})
	g.title = "Hi"
	f := &fakeFetcher{bodies: map[string]string{a: body}}
	store := newFakeStore()
	out, err := crawl(t, f, g, Options{MaxDepth: intPtr(0), Workers: 1, Store: store}, a)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(outputLines(out), []string{a}) {
		t.Fatalf("printed %#v", outputLines(out))
	}
	saved := store.Saved()
	if len(saved) != 1 {
		t.Fatalf("saved %#v", saved)
	}
	want := Page{URL: a, Title: "Hi", HTML: body, Status: 200}
	if saved[0] != want {
		t.Fatalf("saved %#v", saved[0])
	}
}

func TestCrawlDoesNotSaveStoredRedirectTarget(t *testing.T) {
	const (
		a = "https://example.test/a"
		b = "https://example.test/b"
		c = "https://example.test/c"
	)
	g := newGraph(map[string][]string{b: {c}})
	g.allow[a] = true
	f := &fakeFetcher{final: map[string]string{a: b}}
	store := newFakeStore(b)
	out, err := crawl(t, f, g, Options{MaxDepth: intPtr(1), Workers: 1, Store: store}, a)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(outputLines(out), []string{c}) {
		t.Fatalf("printed %#v", outputLines(out))
	}
	if !reflect.DeepEqual(f.Calls(), []string{a, c}) {
		t.Fatalf("fetched %#v", f.Calls())
	}
	if saved := store.SavedURLs(); !reflect.DeepEqual(saved, []string{c}) {
		t.Fatalf("saved %#v", saved)
	}
}

func TestCrawlStoreErrorsStopTheCrawl(t *testing.T) {
	const a = "https://example.test/a"
	g := newGraph(map[string][]string{a: {"https://example.test/b"}})

	existsStore := newFakeStore()
	existsStore.existsErr = errors.New("db down")
	f := &fakeFetcher{}
	if _, err := crawl(t, f, g, Options{Workers: 1, Store: existsStore}, a); err == nil {
		t.Fatal("expected exists error")
	}
	if len(f.Calls()) != 0 {
		t.Fatalf("fetched %#v", f.Calls())
	}

	saveStore := newFakeStore()
	saveStore.saveErr = errors.New("db down")
	f = &fakeFetcher{}
	out, err := crawl(t, f, g, Options{MaxDepth: intPtr(2), Workers: 1, Store: saveStore}, a)
	if err == nil {
		t.Fatal("expected save error")
	}
	if strings.TrimSpace(out) != "" {
		t.Fatalf("printed %q", out)
	}
	if !reflect.DeepEqual(f.Calls(), []string{a}) {
		t.Fatalf("fetched %#v", f.Calls())
	}
}

func TestReadLimited(t *testing.T) {
	got, err := readLimited(strings.NewReader("abcd"), 4)
	if err != nil || string(got) != "abcd" {
		t.Fatalf("got %q err %v", got, err)
	}
	if _, err := readLimited(strings.NewReader("abcde"), 4); err == nil {
		t.Fatal("expected limit error")
	}
}

func crawl(t *testing.T, f Fetcher, e LinkExtractor, opts Options, seed string) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	opts.Out = &buf
	err := New(f, e, opts).Crawl(seed)
	return buf.String(), err
}

func outputLines(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func counts(urls []string) map[string]int {
	m := make(map[string]int, len(urls))
	for _, u := range urls {
		m[u]++
	}
	return m
}

func intPtr(v int) *int { return &v }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type fakeFetcher struct {
	mu     sync.Mutex
	final  map[string]string
	err    map[string]error
	bodies map[string]string
	calls  []string
}

func (f *fakeFetcher) Fetch(_ context.Context, rawURL string) (io.ReadCloser, string, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, rawURL)
	if err := f.err[rawURL]; err != nil {
		return nil, "", 0, err
	}
	final := f.final[rawURL]
	if final == "" {
		final = rawURL
	}
	body := "ok"
	if f.bodies != nil {
		if stored, ok := f.bodies[rawURL]; ok {
			body = stored
		}
	}
	return io.NopCloser(strings.NewReader(body)), final, 200, nil
}

func (f *fakeFetcher) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

type graph struct {
	mu        sync.Mutex
	links     map[string][]string
	allow     map[string]bool
	parseErr  map[string]error
	extracted []string
	title     string
	titleErr  error
}

func newGraph(links map[string][]string) *graph {
	g := &graph{
		links:    links,
		allow:    map[string]bool{},
		parseErr: map[string]error{},
	}
	for from, tos := range links {
		g.allow[from] = true
		for _, to := range tos {
			g.allow[to] = true
		}
	}
	return g
}

func (g *graph) Title(_ io.Reader) (string, error) {
	if g.titleErr != nil {
		return "", g.titleErr
	}
	return g.title, nil
}

func (g *graph) Accept(rawURL string) (string, bool) {
	if !g.allow[rawURL] {
		return "", false
	}
	return rawURL, true
}

func (g *graph) Extract(pageURL string, _ io.Reader) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.extracted = append(g.extracted, pageURL)
	if err := g.parseErr[pageURL]; err != nil {
		return nil, err
	}
	return append([]string(nil), g.links[pageURL]...), nil
}

func (g *graph) Extracted() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.extracted...)
}

type fakeStore struct {
	mu        sync.Mutex
	pages     map[string]Page
	saved     []Page
	existsErr error
	saveErr   error
}

func newFakeStore(existing ...string) *fakeStore {
	s := &fakeStore{pages: map[string]Page{}}
	for _, rawURL := range existing {
		s.pages[rawURL] = Page{URL: rawURL}
	}
	return s
}

func (s *fakeStore) Exists(_ context.Context, rawURL string) (bool, error) {
	if s.existsErr != nil {
		return false, s.existsErr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.pages[rawURL]
	return ok, nil
}

func (s *fakeStore) Save(_ context.Context, page Page) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pages[page.URL] = page
	s.saved = append(s.saved, page)
	return nil
}

func (s *fakeStore) Saved() []Page {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Page(nil), s.saved...)
}

func (s *fakeStore) SavedURLs() []string {
	saved := s.Saved()
	urls := make([]string, len(saved))
	for i, page := range saved {
		urls[i] = page.URL
	}
	return urls
}
