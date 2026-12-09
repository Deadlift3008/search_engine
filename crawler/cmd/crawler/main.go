package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"search_engine/crawler/internal/config"
	"search_engine/crawler/internal/crawler"
	"search_engine/crawler/internal/httpclient"
	"search_engine/crawler/internal/parser"
	"search_engine/crawler/internal/queue"
	"search_engine/crawler/internal/source/wikipedia"
	"search_engine/crawler/internal/storage/postgres"
)

const (
	defaultDepth = 2
	defaultPages = 100

	defaultBrokers    = "localhost:9092"
	defaultURLsTopic  = "crawl.urls"
	defaultPagesTopic = "crawl.pages"
	defaultFetchGroup = "crawler-fetch"
	defaultParseGroup = "crawler-parse"
	defaultRole       = "both"
)

var errDatabaseURL = errors.New("DATABASE_URL is required")

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if err := config.LoadEnv(".env"); err != nil {
		return err
	}
	settings, err := crawlSettings()
	if err != nil {
		return err
	}
	dsn, ok := config.LookupString("DATABASE_URL")
	if !ok {
		return errDatabaseURL
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()

	topics, err := queue.New(settings.brokers)
	if err != nil {
		return err
	}
	defer func() { _ = topics.Close() }()

	store := postgres.New(pool)
	state := dbState{db: store}
	extract := parser.New(wikipedia.ArticleLink)
	fetch := &crawler.FetchWorker{
		Fetcher:    httpclient.New(),
		Accept:     extract.Accept,
		State:      state,
		Publisher:  topics,
		PagesTopic: settings.pagesTopic,
		Out:        os.Stdout,
	}
	parse := &crawler.ParseWorker{
		Extractor: extract,
		State:     state,
		Publisher: topics,
		URLsTopic: settings.urlsTopic,
	}

	if settings.role == "fetch" || settings.role == "both" {
		if err := startFetch(ctx, state, topics, settings); err != nil {
			return err
		}
	}

	errCh := make(chan error, 2)
	running := 0
	if settings.role == "fetch" || settings.role == "both" {
		running++
		go func() {
			errCh <- topics.Consume(ctx, settings.urlsTopic, settings.fetchGroup, fetch.Handle)
		}()
	}
	if settings.role == "parse" || settings.role == "both" {
		running++
		go func() {
			errCh <- topics.Consume(ctx, settings.pagesTopic, settings.parseGroup, parse.Handle)
		}()
	}
	var first error
	for i := 0; i < running; i++ {
		if err := <-errCh; err != nil && first == nil {
			first = err
			stop()
		}
	}
	return first
}

func startFetch(ctx context.Context, state crawler.State, topics *queue.Kafka, settings settings) error {
	canonical, ok := parser.New(wikipedia.ArticleLink).Accept(settings.seed)
	if !ok {
		return fmt.Errorf("seed %q is not an accepted URL", settings.seed)
	}
	if err := state.EnsureState(ctx, settings.depth, settings.pages); err != nil {
		return err
	}
	if _, err := state.EnqueueSeed(ctx, canonical); err != nil {
		return err
	}
	return crawler.PublishUnpublished(ctx, state, topics, settings.urlsTopic)
}

type settings struct {
	seed       string
	depth      int
	pages      int
	role       string
	brokers    string
	urlsTopic  string
	pagesTopic string
	fetchGroup string
	parseGroup string
}

func crawlSettings() (settings, error) {
	cfg := settings{
		seed:       wikipedia.SeedURL,
		depth:      defaultDepth,
		pages:      defaultPages,
		role:       defaultRole,
		brokers:    defaultBrokers,
		urlsTopic:  defaultURLsTopic,
		pagesTopic: defaultPagesTopic,
		fetchGroup: defaultFetchGroup,
		parseGroup: defaultParseGroup,
	}
	if value, ok := config.LookupString("CRAWL_SEED_URL"); ok {
		cfg.seed = value
	}
	depth, ok, err := config.LookupInt("CRAWL_DEPTH")
	if err != nil {
		return settings{}, err
	}
	if ok {
		cfg.depth = depth
	}
	if cfg.depth < 0 {
		return settings{}, fmt.Errorf("max depth must be >= 0")
	}
	cfg.pages, err = intOr("CRAWL_MAX_PAGES", defaultPages)
	if err != nil {
		return settings{}, err
	}
	if cfg.pages < 0 {
		return settings{}, fmt.Errorf("max pages must be >= 0")
	}
	if value, ok := config.LookupString("CRAWL_ROLE"); ok {
		cfg.role = value
	}
	switch cfg.role {
	case "fetch", "parse", "both":
	default:
		return settings{}, fmt.Errorf("CRAWL_ROLE must be fetch, parse, or both")
	}
	if value, ok := config.LookupString("KAFKA_BROKERS"); ok {
		cfg.brokers = value
	}
	if value, ok := config.LookupString("KAFKA_URLS_TOPIC"); ok {
		cfg.urlsTopic = value
	}
	if value, ok := config.LookupString("KAFKA_PAGES_TOPIC"); ok {
		cfg.pagesTopic = value
	}
	if value, ok := config.LookupString("KAFKA_GROUP_FETCH"); ok {
		cfg.fetchGroup = value
	}
	if value, ok := config.LookupString("KAFKA_GROUP_PARSE"); ok {
		cfg.parseGroup = value
	}
	return cfg, nil
}

func intOr(key string, fallback int) (int, error) {
	value, ok, err := config.LookupInt(key)
	if err != nil || !ok {
		return fallback, err
	}
	return value, nil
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
		HTML:     page.HTML,
		Depth:    page.Depth,
		Parsed:   page.Parsed,
		MaxDepth: page.MaxDepth,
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
