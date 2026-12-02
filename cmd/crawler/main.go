package main

import (
	"flag"
	"log"
	"os"

	"search_engine/internal/crawler"
	"search_engine/internal/httpclient"
	"search_engine/internal/parser"
	"search_engine/internal/source/wikipedia"
)

func main() {
	depth := flag.Int("depth", 2, "maximum crawl depth; 0 fetches only the seed")
	pages := flag.Int("pages", 100, "maximum number of pages to fetch")
	workers := flag.Int("workers", 4, "number of concurrent workers")
	flag.Parse()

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
	if err := c.Crawl(wikipedia.SeedURL); err != nil {
		log.Fatal(err)
	}
}
