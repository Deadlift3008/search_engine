package crawler

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestFetchSkipsUnknownURL(t *testing.T) {
	state := newMemory()
	fetch := &failFetcher{}
	worker := &FetchWorker{
		Fetcher: fetch, Accept: acceptSame, State: state, Publisher: &memoryPub{}, PagesTopic: "pages",
	}
	if err := worker.Handle(context.Background(), "https://example.test/missing"); err != nil {
		t.Fatal(err)
	}
	if fetch.calls != 0 {
		t.Fatalf("fetches = %d", fetch.calls)
	}
}

func TestFetchPublishesStoredUnparsedPage(t *testing.T) {
	state := newMemory()
	state.depth["https://example.test/a"] = 0
	state.pages["https://example.test/a"] = PageRecord{HTML: "<p>a</p>", MaxDepth: 2}
	pub := &memoryPub{}
	fetch := &failFetcher{}
	worker := &FetchWorker{
		Fetcher: fetch, Accept: acceptSame, State: state, Publisher: pub, PagesTopic: "pages",
	}
	if err := worker.Handle(context.Background(), "https://example.test/a"); err != nil {
		t.Fatal(err)
	}
	if fetch.calls != 0 {
		t.Fatal("downloaded a stored page")
	}
	if got := pub.joined(); got != "pages https://example.test/a" {
		t.Fatalf("published %q", got)
	}
}

func TestFetchSkipsStoredParsedPage(t *testing.T) {
	state := newMemory()
	state.depth["https://example.test/a"] = 0
	state.pages["https://example.test/a"] = PageRecord{HTML: "<p>a</p>", Parsed: true, MaxDepth: 2}
	pub := &memoryPub{}
	worker := &FetchWorker{
		Fetcher: &failFetcher{}, Accept: acceptSame, State: state, Publisher: pub, PagesTopic: "pages",
	}
	if err := worker.Handle(context.Background(), "https://example.test/a"); err != nil {
		t.Fatal(err)
	}
	if len(pub.messages) != 0 {
		t.Fatalf("published %v", pub.messages)
	}
}

func TestFetchSavesAndPublishes(t *testing.T) {
	state := newMemory()
	state.depth["https://example.test/a"] = 1
	state.maxDepth = 2
	pub := &memoryPub{}
	var out strings.Builder
	worker := &FetchWorker{
		Fetcher:    &bodyFetcher{bodies: map[string]string{"https://example.test/a": "<p>a</p>"}},
		Accept:     acceptSame,
		State:      state,
		Publisher:  pub,
		PagesTopic: "pages",
		Out:        &out,
	}
	if err := worker.Handle(context.Background(), "https://example.test/a"); err != nil {
		t.Fatal(err)
	}
	page := state.pages["https://example.test/a"]
	if page.HTML != "<p>a</p>" || page.Depth != 1 {
		t.Fatalf("page = %+v", page)
	}
	if strings.TrimSpace(out.String()) != "https://example.test/a" {
		t.Fatalf("stdout = %q", out.String())
	}
	if got := pub.joined(); got != "pages https://example.test/a" {
		t.Fatalf("published %q", got)
	}
}

func TestFetchDoesNotPublishStoredRedirect(t *testing.T) {
	state := newMemory()
	state.depth["https://example.test/start"] = 0
	state.pages["https://example.test/final"] = PageRecord{HTML: "<p>final</p>", Parsed: true, MaxDepth: 2}
	pub := &memoryPub{}
	worker := &FetchWorker{
		Fetcher:    &bodyFetcher{final: map[string]string{"https://example.test/start": "https://example.test/final"}},
		Accept:     acceptSame,
		State:      state,
		Publisher:  pub,
		PagesTopic: "pages",
		Out:        io.Discard,
	}
	if err := worker.Handle(context.Background(), "https://example.test/start"); err != nil {
		t.Fatal(err)
	}
	if len(pub.messages) != 0 {
		t.Fatalf("published %v", pub.messages)
	}
	if _, saved := state.pages["https://example.test/start"]; saved {
		t.Fatal("saved the redirect source")
	}
}

func TestFetchRejectsFinalURL(t *testing.T) {
	state := newMemory()
	state.depth["https://example.test/a"] = 0
	worker := &FetchWorker{
		Fetcher:   &bodyFetcher{bodies: map[string]string{"https://example.test/a": "<p>a</p>"}},
		Accept:    func(string) (string, bool) { return "", false },
		State:     state,
		Publisher: &memoryPub{},
		Out:       io.Discard,
	}
	if err := worker.Handle(context.Background(), "https://example.test/a"); err != nil {
		t.Fatal(err)
	}
	if len(state.pages) != 0 {
		t.Fatal("saved a rejected url")
	}
}

func TestFetchLogsDownloadError(t *testing.T) {
	state := newMemory()
	state.depth["https://example.test/a"] = 0
	worker := &FetchWorker{
		Fetcher:   &failFetcher{err: errors.New("timeout")},
		Accept:    acceptSame,
		State:     state,
		Publisher: &memoryPub{},
		Out:       io.Discard,
	}
	if err := worker.Handle(context.Background(), "https://example.test/a"); err != nil {
		t.Fatal(err)
	}
}

func TestParseSkipsLinksAtMaxDepth(t *testing.T) {
	state := newMemory()
	state.pages["https://example.test/a"] = PageRecord{HTML: "<p>a</p>", Depth: 2, MaxDepth: 2}
	extract := &scriptExtractor{title: "A", links: []string{"https://example.test/child"}}
	worker := &ParseWorker{Extractor: extract, State: state, Publisher: &memoryPub{}, URLsTopic: "urls"}
	if err := worker.Handle(context.Background(), "https://example.test/a"); err != nil {
		t.Fatal(err)
	}
	if len(state.finished) != 1 || state.finished[0].title != "A" || state.finished[0].links != nil {
		t.Fatalf("finish = %+v", state.finished)
	}
}

func TestParsePublishesNewLinksOnce(t *testing.T) {
	state := newMemory()
	state.pages["https://example.test/a"] = PageRecord{HTML: "<p>a</p>", Depth: 0, MaxDepth: 2}
	pub := &memoryPub{}
	worker := &ParseWorker{
		Extractor: &scriptExtractor{title: "A", links: []string{"https://example.test/b"}},
		State:     state,
		Publisher: pub,
		URLsTopic: "urls",
	}
	if err := worker.Handle(context.Background(), "https://example.test/a"); err != nil {
		t.Fatal(err)
	}
	if got := pub.joined(); got != "urls https://example.test/b" {
		t.Fatalf("published %q", got)
	}
	if !state.published["https://example.test/b"] {
		t.Fatal("link was not marked published")
	}

	state.pages["https://example.test/a"] = PageRecord{HTML: "<p>a</p>", Depth: 0, Parsed: true, MaxDepth: 2}
	if err := worker.Handle(context.Background(), "https://example.test/a"); err != nil {
		t.Fatal(err)
	}
	if len(state.finished) != 1 {
		t.Fatalf("parsed again: %+v", state.finished)
	}
	if len(pub.messages) != 1 {
		t.Fatalf("published again: %v", pub.messages)
	}
}

func TestReadLimited(t *testing.T) {
	data, err := readLimited(strings.NewReader("abcdef"), 3)
	if err == nil {
		t.Fatalf("data = %q, want limit error", data)
	}
	data, err = readLimited(strings.NewReader("abc"), 3)
	if err != nil || string(data) != "abc" {
		t.Fatalf("data = %q err = %v", data, err)
	}
}

func acceptSame(rawURL string) (string, bool) { return rawURL, true }

type failFetcher struct {
	err   error
	calls int
}

func (f *failFetcher) Fetch(context.Context, string) (io.ReadCloser, string, int, error) {
	f.calls++
	if f.err == nil {
		f.err = errors.New("unexpected fetch")
	}
	return nil, "", 0, f.err
}

type bodyFetcher struct {
	bodies map[string]string
	final  map[string]string
}

func (f *bodyFetcher) Fetch(_ context.Context, rawURL string) (io.ReadCloser, string, int, error) {
	final := rawURL
	if f.final != nil && f.final[rawURL] != "" {
		final = f.final[rawURL]
	}
	body := "<p></p>"
	if f.bodies != nil {
		body = f.bodies[rawURL]
	}
	return io.NopCloser(strings.NewReader(body)), final, 200, nil
}

type scriptExtractor struct {
	title    string
	titleErr error
	links    []string
	linkErr  error
}

func (s *scriptExtractor) Accept(rawURL string) (string, bool) { return rawURL, true }

func (s *scriptExtractor) Title(io.Reader) (string, error) {
	if s.titleErr != nil {
		return "", s.titleErr
	}
	return s.title, nil
}

func (s *scriptExtractor) Extract(string, io.Reader) ([]string, error) {
	if s.linkErr != nil {
		return nil, s.linkErr
	}
	return s.links, nil
}

type finishCall struct {
	url   string
	title string
	links []string
}

type memory struct {
	depth     map[string]int
	pages     map[string]PageRecord
	maxDepth  int
	finished  []finishCall
	unpub     []string
	published map[string]bool
}

func newMemory() *memory {
	return &memory{
		depth:     map[string]int{},
		pages:     map[string]PageRecord{},
		published: map[string]bool{},
	}
}

func (m *memory) Exists(_ context.Context, rawURL string) (bool, error) {
	_, ok := m.pages[rawURL]
	return ok, nil
}

func (m *memory) Depth(_ context.Context, rawURL string) (int, bool, error) {
	depth, ok := m.depth[rawURL]
	return depth, ok, nil
}

func (m *memory) SaveRaw(_ context.Context, rawURL, html string, status, depth int) (bool, error) {
	if _, ok := m.pages[rawURL]; ok {
		return false, nil
	}
	m.pages[rawURL] = PageRecord{HTML: html, Depth: depth, MaxDepth: m.maxDepth}
	m.depth[rawURL] = depth
	_ = status
	return true, nil
}

func (m *memory) Load(_ context.Context, rawURL string) (PageRecord, bool, error) {
	page, ok := m.pages[rawURL]
	return page, ok, nil
}

func (m *memory) FinishParse(_ context.Context, rawURL, title string, links []string) ([]string, error) {
	m.finished = append(m.finished, finishCall{url: rawURL, title: title, links: links})
	page := m.pages[rawURL]
	page.Parsed = true
	m.pages[rawURL] = page
	m.unpub = append(m.unpub, links...)
	return append([]string(nil), links...), nil
}

func (m *memory) Unpublished(context.Context) ([]string, error) {
	var urls []string
	for _, rawURL := range m.unpub {
		if !m.published[rawURL] {
			urls = append(urls, rawURL)
		}
	}
	return urls, nil
}

func (m *memory) MarkPublished(_ context.Context, rawURL string) error {
	m.published[rawURL] = true
	return nil
}

func (m *memory) EnsureState(context.Context, int, int) error { return nil }

func (m *memory) EnqueueSeed(context.Context, string) (bool, error) { return false, nil }

type memoryPub struct {
	messages []string
}

func (p *memoryPub) Publish(_ context.Context, topic, rawURL string) error {
	p.messages = append(p.messages, topic+" "+rawURL)
	return nil
}

func (p *memoryPub) joined() string { return strings.Join(p.messages, "\n") }
