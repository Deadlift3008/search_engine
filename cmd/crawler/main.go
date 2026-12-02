package main

import (
	"context"
	"flag"
	"log"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"search_engine/internal/config"
	"search_engine/internal/crawler"
	"search_engine/internal/httpclient"
	"search_engine/internal/parser"
	"search_engine/internal/source/wikipedia"
	"search_engine/internal/storage/postgres"
)

func main() {
	if err := config.LoadEnv(".env"); err != nil {
		log.Fatal(err)
	}

	depth := flag.Int("depth", 2, "maximum crawl depth; 0 fetches only the seed (env CRAWL_DEPTH)")
	pages := flag.Int("pages", 100, "maximum number of pages to fetch (env CRAWL_MAX_PAGES)")
	workers := flag.Int("workers", 4, "number of concurrent workers (env CRAWL_WORKERS)")
	seed := flag.String("seed", wikipedia.SeedURL, "page to start from (env CRAWL_SEED_URL)")
	flag.Parse()

	if err := applyEnv(depth, pages, workers, seed); err != nil {
		log.Fatal(err)
	}
	dsn, ok := config.LookupString("DATABASE_URL")
	if !ok {
		log.Fatal("DATABASE_URL is required")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	db := postgres.New(pool)
	if err := db.Migrate(ctx); err != nil {
		log.Fatal(err)
	}

	c := crawler.New(
		httpclient.New(),
		parser.New(wikipedia.ArticleLink),
		crawler.Options{
			MaxDepth: depth,
			MaxPages: *pages,
			Workers:  *workers,
			Out:      os.Stdout,
			Store:    pageStore{db: db},
		},
	)
	if err := c.Crawl(*seed); err != nil {
		log.Fatal(err)
	}
}

// applyEnv fills flags that were not set on the command line from the environment.
// An explicit flag wins over .env and the process environment.
func applyEnv(depth, pages, workers *int, seed *string) error {
	if !flagSet("depth") {
		value, ok, err := config.LookupInt("CRAWL_DEPTH")
		if err != nil {
			return err
		}
		if ok {
			*depth = value
		}
	}
	if !flagSet("pages") {
		value, ok, err := config.LookupInt("CRAWL_MAX_PAGES")
		if err != nil {
			return err
		}
		if ok {
			*pages = value
		}
	}
	if !flagSet("workers") {
		value, ok, err := config.LookupInt("CRAWL_WORKERS")
		if err != nil {
			return err
		}
		if ok {
			*workers = value
		}
	}
	if !flagSet("seed") {
		if value, ok := config.LookupString("CRAWL_SEED_URL"); ok {
			*seed = value
		}
	}
	return nil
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

func flagSet(name string) bool {
	set := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}
