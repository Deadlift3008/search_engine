package main

import (
	"flag"
	"log"
	"os"

	"search_engine/internal/config"
	"search_engine/internal/crawler"
	"search_engine/internal/httpclient"
	"search_engine/internal/parser"
	"search_engine/internal/source/wikipedia"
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

	c := crawler.New(
		httpclient.New(),
		parser.New(wikipedia.ArticleLink),
		crawler.Options{
			MaxDepth: depth,
			MaxPages: *pages,
			Workers:  *workers,
			Out:      os.Stdout,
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

func flagSet(name string) bool {
	set := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}
