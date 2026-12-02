// Package crawler walks pages breadth-first with a bounded worker pool.
package crawler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"

	"search_engine/internal/workerpool"
)

const (
	defaultMaxDepth = 2
	defaultMaxPages = 100
	defaultWorkers  = 4
)

// Crawler visits pages starting from a seed URL.
type Crawler interface {
	Crawl(seed string) error
}

// Fetcher downloads one page. finalURL is the URL after redirects.
type Fetcher interface {
	Fetch(ctx context.Context, rawURL string) (body io.ReadCloser, finalURL string, err error)
}

// LinkExtractor pulls the next pages out of a document and decides which URLs are in scope.
type LinkExtractor interface {
	Extract(pageURL string, r io.Reader) ([]string, error)
	Accept(rawURL string) (canonical string, ok bool)
}

// Options configures limits and where visited URLs are written.
// A nil MaxDepth means 2. A pointer to 0 fetches only the seed.
// Zero MaxPages, Workers, and Out mean 100, 4, and stdout.
// Negative values make Crawl return an error.
type Options struct {
	MaxDepth *int
	MaxPages int
	Workers  int
	Out      io.Writer
}

type config struct {
	maxDepth int
	maxPages int
	workers  int
	out      io.Writer
}

func (o Options) config() (config, error) {
	cfg := config{
		maxDepth: defaultMaxDepth,
		maxPages: defaultMaxPages,
		workers:  defaultWorkers,
		out:      os.Stdout,
	}
	if o.MaxDepth != nil {
		if *o.MaxDepth < 0 {
			return config{}, fmt.Errorf("max depth must be >= 0")
		}
		cfg.maxDepth = *o.MaxDepth
	}
	if o.MaxPages < 0 {
		return config{}, fmt.Errorf("max pages must be >= 0")
	}
	if o.MaxPages > 0 {
		cfg.maxPages = o.MaxPages
	}
	if o.Workers < 0 {
		return config{}, fmt.Errorf("workers must be >= 0")
	}
	if o.Workers > 0 {
		cfg.workers = o.Workers
	}
	if o.Out != nil {
		cfg.out = o.Out
	}
	return cfg, nil
}

type crawler struct {
	fetcher   Fetcher
	extractor LinkExtractor
	opts      Options
}

type task struct {
	url   string
	depth int
}

type result struct {
	requested string
	finalURL  string
	depth     int
	links     []string
	fetchErr  error
	parseErr  error
	rejected  bool
}

// New returns a crawler that downloads with fetcher and discovers links with extractor.
func New(fetcher Fetcher, extractor LinkExtractor, opts Options) Crawler {
	return &crawler{fetcher: fetcher, extractor: extractor, opts: opts}
}

// Crawl fetches seed and pages linked from it until the depth or page limit is reached.
// The seed depth is 0. A page is fetched while its depth is less than or equal to maxDepth.
// maxPages counts pages scheduled for fetch, including the seed.
// Each accepted URL is fetched once. Successful pages are written to Out, one URL per line.
// A page that fails to download is logged and skipped. Crawl returns an error only when
// the options are invalid or the seed is not accepted.
func (c *crawler) Crawl(seed string) error {
	cfg, err := c.opts.config()
	if err != nil {
		return err
	}
	if c.fetcher == nil || c.extractor == nil {
		return errors.New("crawler requires a fetcher and a link extractor")
	}
	canonical, ok := c.extractor.Accept(seed)
	if !ok {
		return fmt.Errorf("seed %q is not an accepted URL", seed)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	results := make(chan result, cfg.workers)
	pool := workerpool.New[task](cfg.workers)
	pool.Start(ctx, func(ctx context.Context, job task) {
		results <- c.perform(ctx, job, cfg.maxDepth)
	})
	defer pool.Close()

	queue := []task{{url: canonical, depth: 0}}
	visited := map[string]struct{}{canonical: {}}
	scheduled := 1
	inFlight := 0

	for len(queue) > 0 || inFlight > 0 {
		var jobs chan<- task
		var job task
		if len(queue) > 0 {
			jobs = pool.Jobs()
			job = queue[0]
		}
		select {
		case jobs <- job:
			queue = queue[1:]
			inFlight++
		case res := <-results:
			inFlight--
			c.observe(res, &queue, visited, &scheduled, cfg)
		}
	}
	return nil
}

func (c *crawler) perform(ctx context.Context, job task, maxDepth int) result {
	res := result{requested: job.url, depth: job.depth}
	body, finalURL, err := c.fetcher.Fetch(ctx, job.url)
	if err != nil {
		res.fetchErr = err
		return res
	}
	if body == nil {
		res.fetchErr = errors.New("empty response body")
		return res
	}
	defer body.Close()

	canonical, ok := c.extractor.Accept(finalURL)
	if !ok {
		res.rejected = true
		return res
	}
	res.finalURL = canonical
	if job.depth >= maxDepth {
		return res
	}
	links, err := c.extractor.Extract(canonical, body)
	if err != nil {
		res.parseErr = err
		return res
	}
	res.links = links
	return res
}

func (c *crawler) observe(res result, queue *[]task, visited map[string]struct{}, scheduled *int, cfg config) {
	if res.fetchErr != nil {
		log.Printf("fetch %s: %v", res.requested, res.fetchErr)
		return
	}
	if res.rejected {
		return
	}

	fmt.Fprintln(cfg.out, res.finalURL)
	visited[res.finalURL] = struct{}{}
	if res.parseErr != nil {
		log.Printf("parse %s: %v", res.finalURL, res.parseErr)
		return
	}
	if res.depth >= cfg.maxDepth {
		return
	}

	for _, link := range res.links {
		if *scheduled >= cfg.maxPages {
			return
		}
		canonical, ok := c.extractor.Accept(link)
		if !ok {
			continue
		}
		if _, seen := visited[canonical]; seen {
			continue
		}
		nextDepth := res.depth + 1
		if nextDepth > cfg.maxDepth {
			continue
		}
		visited[canonical] = struct{}{}
		*queue = append(*queue, task{url: canonical, depth: nextDepth})
		*scheduled++
	}
}
