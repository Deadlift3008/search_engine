package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"search_engine/indexer/internal/config"
	"search_engine/indexer/internal/crawlerapi"
	"search_engine/indexer/internal/elastic"
	"search_engine/indexer/internal/embedding"
	"search_engine/indexer/internal/indexer"
	"search_engine/indexer/internal/schema"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if err := config.LoadEnv(".env"); err != nil {
		return err
	}
	settings, err := loadSettings()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	api, err := crawlerapi.New(settings.crawlerAPI)
	if err != nil {
		return err
	}
	search, err := elastic.New(settings.elasticsearchURL, settings.indexName)
	if err != nil {
		return err
	}
	search, err = search.WithEmbedding(settings.embeddingModel, settings.embeddingDims)
	if err != nil {
		return err
	}
	embedder, err := embedding.New(settings.embeddingAddr, settings.embeddingDims)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := embedder.Close(); cerr != nil {
			log.Printf("embedding close: %v", cerr)
		}
	}()
	log.SetPrefix("indexer: ")
	log.Printf("crawler=%s elasticsearch=%s embedding=%s model=%s dims=%d index=%s workers=%d batch=%d",
		settings.crawlerAPI, settings.elasticsearchURL, settings.embeddingAddr, settings.embeddingModel, settings.embeddingDims, settings.indexName, settings.workers, settings.batchSize)
	switch {
	case len(os.Args) == 1:
		svc := &indexer.Service{
			Source:        apiSource{client: api},
			Index:         esIndex{client: search},
			Embedder:      embedder,
			EmbeddingDims: settings.embeddingDims,
			Workers:       settings.workers,
			BatchSize:     settings.batchSize,
			BackoffBase:   settings.backoffBase,
			BackoffMax:    settings.backoffMax,
		}
		return svc.Run(ctx)
	case os.Args[1] == "reindex" && len(os.Args) == 2:
		return indexer.Reindex(ctx, apiExport{client: api}, esIndex{client: search}, embedder, settings.embeddingDims, schema.Version, settings.batchSize)
	case os.Args[1] == "switch" && len(os.Args) == 3:
		version, err := positiveArg(os.Args[2])
		if err != nil {
			return err
		}
		return search.Switch(ctx, version)
	default:
		return errors.New("usage: indexer [reindex|switch VERSION]")
	}
}

type settings struct {
	crawlerAPI       string
	elasticsearchURL string
	embeddingAddr    string
	embeddingModel   string
	embeddingDims    int
	indexName        string
	batchSize        int
	workers          int
	backoffBase      time.Duration
	backoffMax       time.Duration
}

func loadSettings() (settings, error) {
	apiURL, ok := config.LookupString("CRAWLER_API_URL")
	if !ok {
		return settings{}, errors.New("CRAWLER_API_URL is required")
	}
	esURL, ok := config.LookupString("ELASTICSEARCH_URL")
	if !ok {
		return settings{}, errors.New("ELASTICSEARCH_URL is required")
	}
	embedAddr, ok := config.LookupString("EMBEDDING_ADDR")
	if !ok {
		return settings{}, errors.New("EMBEDDING_ADDR is required")
	}
	embedModel := schema.DefaultEmbeddingModel
	if value, found := config.LookupString("EMBEDDING_MODEL"); found {
		embedModel = value
	}
	embedDims, err := positiveInt("EMBEDDING_DIMS", schema.DefaultEmbeddingDims)
	if err != nil {
		return settings{}, err
	}
	indexName := "wiki_pages"
	if value, found := config.LookupString("INDEX_NAME"); found {
		indexName = value
	}
	batchSize, err := positiveInt("INDEX_BATCH_SIZE", 100)
	if err != nil {
		return settings{}, err
	}
	workers, err := positiveInt("INDEX_WORKERS", 4)
	if err != nil {
		return settings{}, err
	}
	base, err := positiveDuration("INDEX_BACKOFF_BASE", 200*time.Millisecond)
	if err != nil {
		return settings{}, err
	}
	maxWait, err := positiveDuration("INDEX_BACKOFF_MAX", 30*time.Second)
	if err != nil {
		return settings{}, err
	}
	if maxWait < base {
		return settings{}, errors.New("INDEX_BACKOFF_MAX must be >= INDEX_BACKOFF_BASE")
	}
	return settings{
		crawlerAPI:       apiURL,
		elasticsearchURL: esURL,
		embeddingAddr:    embedAddr,
		embeddingModel:   embedModel,
		embeddingDims:    embedDims,
		indexName:        indexName,
		batchSize:        batchSize,
		workers:          workers,
		backoffBase:      base,
		backoffMax:       maxWait,
	}, nil
}

func positiveArg(raw string) (int, error) {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("version must be positive")
	}
	return n, nil
}

func positiveInt(key string, fallback int) (int, error) {
	n, ok, err := config.LookupInt(key)
	if err != nil {
		return 0, err
	}
	if !ok {
		return fallback, nil
	}
	if n < 1 {
		return 0, fmt.Errorf("%s must be positive", key)
	}
	return n, nil
}

func positiveDuration(key string, fallback time.Duration) (time.Duration, error) {
	d, ok, err := config.LookupDuration(key)
	if err != nil {
		return 0, err
	}
	if !ok {
		return fallback, nil
	}
	if d <= 0 {
		return 0, fmt.Errorf("%s must be positive", key)
	}
	return d, nil
}

type apiSource struct {
	client *crawlerapi.Client
}

func (s apiSource) Deliver(ctx context.Context, limit int) ([]indexer.Page, error) {
	rows, err := s.client.Deliver(ctx, limit)
	if err != nil {
		return nil, err
	}
	pages := make([]indexer.Page, len(rows))
	for i, row := range rows {
		pages[i] = indexer.Page{ID: row.ID, URL: row.URL, HTML: row.HTML, Attempt: row.Attempt}
	}
	return pages, nil
}

func (s apiSource) Ack(ctx context.Context, pages []indexer.Ack) error {
	return s.client.Ack(ctx, refs(pages))
}

func (s apiSource) Fail(ctx context.Context, pages []indexer.Ack) error {
	return s.client.Fail(ctx, refs(pages))
}

func refs(pages []indexer.Ack) []crawlerapi.Ref {
	out := make([]crawlerapi.Ref, len(pages))
	for i, page := range pages {
		out[i] = crawlerapi.Ref{ID: page.ID, Attempt: page.Attempt}
	}
	return out
}

type apiExport struct {
	client *crawlerapi.Client
}

func (s apiExport) Export(ctx context.Context, afterID int64, limit int) ([]indexer.Page, error) {
	rows, err := s.client.Export(ctx, afterID, limit)
	if err != nil {
		return nil, err
	}
	pages := make([]indexer.Page, len(rows))
	for i, row := range rows {
		pages[i] = indexer.Page{ID: row.ID, URL: row.URL, HTML: row.HTML}
	}
	return pages, nil
}

type esIndex struct {
	client *elastic.Client
}

func (e esIndex) EnsureIndex(ctx context.Context) error {
	return e.client.EnsureIndex(ctx)
}

func (e esIndex) CreateVersion(ctx context.Context, version int) error {
	return e.client.CreateVersion(ctx, version)
}

func (e esIndex) Bulk(ctx context.Context, docs []indexer.Document) ([]indexer.BulkResult, error) {
	return bulkResults(e.client.Bulk(ctx, docs))
}

func (e esIndex) BulkVersion(ctx context.Context, version int, docs []indexer.Document) ([]indexer.BulkResult, error) {
	return bulkResults(e.client.BulkVersion(ctx, version, docs))
}

func (e esIndex) RefreshVersion(ctx context.Context, version int) error {
	return e.client.RefreshVersion(ctx, version)
}

func bulkResults(items []elastic.Item, err error) ([]indexer.BulkResult, error) {
	if err != nil {
		return nil, err
	}
	results := make([]indexer.BulkResult, len(items))
	for i, item := range items {
		results[i] = indexer.BulkResult{ID: item.ID, OK: item.OK, Reason: item.Reason}
	}
	return results, nil
}
