package crawler_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/segmentio/kafka-go"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"search_engine/crawler/internal/crawler"
	"search_engine/crawler/internal/httpclient"
	"search_engine/crawler/internal/parser"
	"search_engine/crawler/internal/queue"
	"search_engine/crawler/internal/source/wikipedia"
	"search_engine/crawler/internal/storage/postgres"
)

func TestCrawlPipeline(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	brokers := os.Getenv("KAFKA_BROKERS")
	if dsn == "" || brokers == "" {
		t.Skip("DATABASE_URL and KAFKA_BROKERS are required")
	}

	ctx := context.Background()
	pool := openPool(ctx, t, dsn)
	store := postgres.New(pool)
	state := dbState{db: store}
	snap, created := snapshotCrawlState(ctx, t, pool)
	if created {
		if err := state.EnsureState(ctx, 2, 100); err != nil {
			t.Fatal(err)
		}
	}

	id := time.Now().UnixNano()
	seed := fmt.Sprintf("https://en.wikipedia.org/wiki/ItSeed%d", id)
	child := fmt.Sprintf("https://en.wikipedia.org/wiki/ItChild%d", id)
	extra := fmt.Sprintf("https://en.wikipedia.org/wiki/ItExtra%d", id)
	grand := fmt.Sprintf("https://en.wikipedia.org/wiki/ItGrand%d", id)
	urlsTopic := fmt.Sprintf("crawl.urls.it.%d", id)
	pagesTopic := fmt.Sprintf("crawl.pages.it.%d", id)
	foreign := unpublishedExcept(ctx, t, pool, seed)

	runCtx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_, _ = pool.Exec(context.Background(), `DELETE FROM frontier WHERE url = ANY($1)`, []string{seed, child, extra, grand})
		_, _ = pool.Exec(context.Background(), `DELETE FROM pages WHERE url = ANY($1)`, []string{seed, child, extra, grand})
		if len(foreign) > 0 {
			_, _ = pool.Exec(context.Background(), `UPDATE frontier SET published = FALSE WHERE url = ANY($1)`, foreign)
		}
		restoreCrawlState(context.Background(), t, pool, snap, created)
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var title, body string
		switch r.URL.Path {
		case "/wiki/" + titleOf(seed):
			title, body = "Seed", fmt.Sprintf(`<a href="/wiki/%s">child</a><a href="/wiki/%s">extra</a>`, titleOf(child), titleOf(extra))
		case "/wiki/" + titleOf(child):
			title, body = "Child", fmt.Sprintf(`<a href="/wiki/%s">grand</a>`, titleOf(grand))
		case "/wiki/" + titleOf(extra):
			title, body = "Extra", fmt.Sprintf(`<a href="/wiki/%s">grand</a>`, titleOf(grand))
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if _, err := fmt.Fprintf(w, "<html><head><title>%s</title></head><body>%s</body></html>", title, body); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	t.Cleanup(srv.Close)

	client := httpclient.NewWithHTTPClient(&http.Client{
		Timeout:   15 * time.Second,
		Transport: rewriteTransport{base: http.DefaultTransport, dest: srv.URL},
	})
	extract := parser.New(wikipedia.ArticleLink)
	topics, err := queue.New(brokers)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = topics.Close() })

	fetch := &crawler.FetchWorker{
		Fetcher:    client,
		Accept:     extract.Accept,
		State:      state,
		Publisher:  topics,
		PagesTopic: pagesTopic,
		Out:        io.Discard,
	}
	parse := &crawler.ParseWorker{
		Extractor: extract,
		State:     state,
		Publisher: topics,
		URLsTopic: urlsTopic,
	}

	createTopics(t, brokers, urlsTopic, pagesTopic)

	var scheduled int
	if err := pool.QueryRow(ctx, `SELECT scheduled FROM crawl_state WHERE id`).Scan(&scheduled); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE crawl_state SET max_depth = 1, max_pages = $1 WHERE id`, scheduled+2); err != nil {
		t.Fatal(err)
	}
	if _, err := state.EnqueueSeed(ctx, seed); err != nil {
		t.Fatal(err)
	}
	if err := crawler.PublishUnpublished(ctx, state, topics, urlsTopic); err != nil {
		t.Fatal(err)
	}

	errCh := make(chan error, 2)
	go func() {
		errCh <- topics.Consume(runCtx, urlsTopic, fmt.Sprintf("crawler-fetch-it-%d", id), fetch.Handle)
	}()
	go func() {
		errCh <- topics.Consume(runCtx, pagesTopic, fmt.Sprintf("crawler-parse-it-%d", id), parse.Handle)
	}()

	deadline := time.Now().Add(20 * time.Second)
	var ready bool
	for time.Now().Before(deadline) {
		select {
		case err := <-errCh:
			if err != nil {
				t.Fatal(err)
			}
		default:
		}
		if pipelineReady(ctx, t, pool, seed, child, extra, grand) {
			ready = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatal("pipeline did not finish before the deadline")
	}

	pagesBefore := countPages(ctx, t, pool, seed, child, extra, grand)
	if err := topics.Publish(ctx, urlsTopic, seed); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatal(err)
		}
	default:
	}
	if got := countPages(ctx, t, pool, seed, child, extra, grand); got != pagesBefore {
		t.Fatalf("pages after republish = %d, want %d", got, pagesBefore)
	}
	assertAbsent(ctx, t, pool, extra, grand)
}

func createTopics(t *testing.T, brokers, urlsTopic, pagesTopic string) {
	t.Helper()
	broker, _, _ := strings.Cut(brokers, ",")
	broker = strings.TrimSpace(broker)
	conn, err := kafka.Dial("tcp", broker)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	err = conn.CreateTopics(
		kafka.TopicConfig{Topic: urlsTopic, NumPartitions: 1, ReplicationFactor: 1},
		kafka.TopicConfig{Topic: pagesTopic, NumPartitions: 1, ReplicationFactor: 1},
	)
	if err != nil {
		t.Fatal(err)
	}
}

func pipelineReady(ctx context.Context, t *testing.T, pool *pgxpool.Pool, seed, child, extra, grand string) bool {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT url, title, html, status, parsed_at IS NOT NULL
		FROM pages
		WHERE url = ANY($1)
	`, []string{seed, child, extra, grand})
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	seen := map[string]struct{}{}
	for rows.Next() {
		var rawURL, html string
		var title *string
		var status int
		var parsed bool
		if err := rows.Scan(&rawURL, &title, &html, &status, &parsed); err != nil {
			t.Fatal(err)
		}
		if rawURL != seed && rawURL != child {
			t.Fatalf("unexpected page %s", rawURL)
		}
		wantTitle := "Child"
		if rawURL == seed {
			wantTitle = "Seed"
		}
		if title == nil || *title != wantTitle || status != http.StatusOK || !parsed || html == "" {
			return false
		}
		seen[rawURL] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 {
		return false
	}
	return !frontierHas(ctx, t, pool, extra, grand)
}

func assertAbsent(ctx context.Context, t *testing.T, pool *pgxpool.Pool, urls ...string) {
	t.Helper()
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pages WHERE url = ANY($1)`, urls).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("pages contains %d excluded urls", n)
	}
	if frontierHas(ctx, t, pool, urls...) {
		t.Fatal("frontier contains an excluded url")
	}
}

func frontierHas(ctx context.Context, t *testing.T, pool *pgxpool.Pool, urls ...string) bool {
	t.Helper()
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM frontier WHERE url = ANY($1)`, urls).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n != 0
}

func countPages(ctx context.Context, t *testing.T, pool *pgxpool.Pool, urls ...string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pages WHERE url = ANY($1)`, urls).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func titleOf(rawURL string) string {
	const prefix = "https://en.wikipedia.org/wiki/"
	return rawURL[len(prefix):]
}

type rewriteTransport struct {
	base http.RoundTripper
	dest string
}

func (t rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	dest, err := url.Parse(t.dest)
	if err != nil {
		return nil, err
	}
	clone := req.Clone(req.Context())
	clone.URL.Scheme = dest.Scheme
	clone.URL.Host = dest.Host
	clone.Host = dest.Host
	resp, err := t.base.RoundTrip(clone)
	if resp != nil {
		resp.Request = req
	}
	return resp, err
}

type dbState struct {
	db *postgres.Store
}

func (s dbState) Exists(ctx context.Context, rawURL string) (bool, error) {
	return s.db.Exists(ctx, rawURL)
}

func (s dbState) Depth(ctx context.Context, rawURL string) (int, bool, error) {
	return s.db.Depth(ctx, rawURL)
}

func (s dbState) SaveRaw(ctx context.Context, rawURL, html string, status, depth int) (bool, error) {
	return s.db.SaveRaw(ctx, rawURL, html, status, depth)
}

func (s dbState) Load(ctx context.Context, rawURL string) (crawler.PageRecord, bool, error) {
	page, ok, err := s.db.Load(ctx, rawURL)
	if err != nil || !ok {
		return crawler.PageRecord{}, ok, err
	}
	return crawler.PageRecord{
		HTML: page.HTML, Depth: page.Depth, Parsed: page.Parsed, MaxDepth: page.MaxDepth,
	}, true, nil
}

func (s dbState) FinishParse(ctx context.Context, rawURL, title string, links []string) ([]string, error) {
	return s.db.FinishParse(ctx, rawURL, title, links)
}

func (s dbState) Unpublished(ctx context.Context) ([]string, error) {
	return s.db.Unpublished(ctx)
}

func (s dbState) MarkPublished(ctx context.Context, rawURL string) error {
	return s.db.MarkPublished(ctx, rawURL)
}

func (s dbState) EnsureState(ctx context.Context, maxDepth, maxPages int) error {
	return s.db.EnsureState(ctx, maxDepth, maxPages)
}

func (s dbState) EnqueueSeed(ctx context.Context, rawURL string) (bool, error) {
	return s.db.EnqueueSeed(ctx, rawURL)
}

type crawlSnap struct {
	maxDepth  int
	maxPages  int
	scheduled int
}

func openPool(ctx context.Context, t *testing.T, dsn string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := goose.Up(sqlDB, migrationsDir(t)); err != nil {
		t.Fatal(err)
	}
	return pool
}

func snapshotCrawlState(ctx context.Context, t *testing.T, pool *pgxpool.Pool) (crawlSnap, bool) {
	t.Helper()
	var snap crawlSnap
	err := pool.QueryRow(ctx, `SELECT max_depth, max_pages, scheduled FROM crawl_state WHERE id`).Scan(&snap.maxDepth, &snap.maxPages, &snap.scheduled)
	if errors.Is(err, pgx.ErrNoRows) {
		return crawlSnap{}, true
	}
	if err != nil {
		t.Fatal(err)
	}
	return snap, false
}

func restoreCrawlState(ctx context.Context, t *testing.T, pool *pgxpool.Pool, snap crawlSnap, created bool) {
	t.Helper()
	if created {
		if _, err := pool.Exec(ctx, `DELETE FROM crawl_state`); err != nil {
			t.Error(err)
		}
		return
	}
	_, err := pool.Exec(ctx, `UPDATE crawl_state SET max_depth = $1, max_pages = $2, scheduled = $3 WHERE id`, snap.maxDepth, snap.maxPages, snap.scheduled)
	if err != nil {
		t.Error(err)
	}
}

func unpublishedExcept(ctx context.Context, t *testing.T, pool *pgxpool.Pool, seed string) []string {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT url FROM frontier WHERE NOT published AND url <> $1`, seed)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var urls []string
	for rows.Next() {
		var rawURL string
		if err := rows.Scan(&rawURL); err != nil {
			t.Fatal(err)
		}
		urls = append(urls, rawURL)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return urls
}

func migrationsDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime caller")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "migrations")
}
