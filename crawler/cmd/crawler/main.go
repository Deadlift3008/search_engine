package main

import (
	"context"
	"errors"
	"log"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"search_engine/crawler/internal/config"
	"search_engine/crawler/internal/crawler"
	"search_engine/crawler/internal/httpclient"
	"search_engine/crawler/internal/parser"
	"search_engine/crawler/internal/source/wikipedia"
	"search_engine/crawler/internal/storage/postgres"
)

const (
	defaultDepth   = 2
	defaultPages   = 100
	defaultWorkers = 4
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

	seed, depth, pages, workers, err := crawlSettings()
	if err != nil {
		return err
	}
	dsn, ok := config.LookupString("DATABASE_URL")
	if !ok {
		return errDatabaseURL
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()

	c := crawler.New(
		httpclient.New(),
		parser.New(wikipedia.ArticleLink),
		crawler.Options{
			MaxDepth: depth,
			MaxPages: pages,
			Workers:  workers,
			Out:      os.Stdout,
			Store:    pageStore{db: postgres.New(pool)},
		},
	)
	return c.Crawl(seed)
}

// crawlSettings reads the crawl limits from the environment.
// A missing value keeps the default. CRAWL_DEPTH=0 is kept, because it means "seed only".
func crawlSettings() (seed string, depth *int, pages, workers int, err error) {
	seed = wikipedia.SeedURL
	if value, ok := config.LookupString("CRAWL_SEED_URL"); ok {
		seed = value
	}

	depthValue, ok, err := config.LookupInt("CRAWL_DEPTH")
	if err != nil {
		return "", nil, 0, 0, err
	}
	if !ok {
		depthValue = defaultDepth
	}
	depth = &depthValue

	pages, err = intOr("CRAWL_MAX_PAGES", defaultPages)
	if err != nil {
		return "", nil, 0, 0, err
	}
	workers, err = intOr("CRAWL_WORKERS", defaultWorkers)
	if err != nil {
		return "", nil, 0, 0, err
	}
	return seed, depth, pages, workers, nil
}

func intOr(key string, fallback int) (int, error) {
	value, ok, err := config.LookupInt(key)
	if err != nil || !ok {
		return fallback, err
	}
	return value, nil
}

type pageStore struct {
	db *postgres.Store
}

func (s pageStore) Exists(ctx context.Context, rawURL string) (bool, error) {
	return s.db.Exists(ctx, rawURL)
}

func (s pageStore) Save(ctx context.Context, page crawler.Page) error {
	return s.db.Save(ctx, postgres.Page{
		URL:    page.URL,
		Title:  page.Title,
		HTML:   page.HTML,
		Status: page.Status,
	})
}
