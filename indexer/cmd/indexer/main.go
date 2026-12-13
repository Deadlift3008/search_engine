package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"search_engine/indexer/internal/config"
	"search_engine/indexer/internal/elastic"
	"search_engine/indexer/internal/indexer"
	"search_engine/indexer/internal/storage/postgres"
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

	pool, err := pgxpool.New(ctx, settings.databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	client, err := elastic.New(settings.elasticsearchURL, settings.indexName)
	if err != nil {
		return err
	}
	svc := &indexer.Service{
		Store:        pgStore{db: postgres.New(pool)},
		Index:        esIndex{client: client},
		Workers:      settings.workers,
		BatchSize:    settings.batchSize,
		PollInterval: settings.pollInterval,
		Lease:        settings.lease,
	}
	return svc.Run(ctx)
}

type settings struct {
	databaseURL      string
	elasticsearchURL string
	indexName        string
	batchSize        int
	workers          int
	pollInterval     time.Duration
	lease            time.Duration
}

func loadSettings() (settings, error) {
	dsn, ok := config.LookupString("DATABASE_URL")
	if !ok {
		return settings{}, errors.New("DATABASE_URL is required")
	}
	esURL, ok := config.LookupString("ELASTICSEARCH_URL")
	if !ok {
		return settings{}, errors.New("ELASTICSEARCH_URL is required")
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
	poll, err := positiveDuration("INDEX_POLL_INTERVAL", 2*time.Second)
	if err != nil {
		return settings{}, err
	}
	lease, err := positiveDuration("INDEX_LEASE", 5*time.Minute)
	if err != nil {
		return settings{}, err
	}
	return settings{
		databaseURL:      dsn,
		elasticsearchURL: esURL,
		indexName:        indexName,
		batchSize:        batchSize,
		workers:          workers,
		pollInterval:     poll,
		lease:            lease,
	}, nil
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

type pgStore struct {
	db *postgres.Store
}

func (s pgStore) Claim(ctx context.Context, batch int, lease time.Duration) ([]indexer.Page, error) {
	rows, err := s.db.Claim(ctx, batch, lease)
	if err != nil {
		return nil, err
	}
	pages := make([]indexer.Page, len(rows))
	for i, row := range rows {
		pages[i] = indexer.Page{ID: row.ID, URL: row.URL, HTML: row.HTML}
	}
	return pages, nil
}

func (s pgStore) MarkIndexed(ctx context.Context, ids []int64) error {
	return s.db.MarkIndexed(ctx, ids)
}

func (s pgStore) MarkFailed(ctx context.Context, ids []int64) error {
	return s.db.MarkFailed(ctx, ids)
}

type esIndex struct {
	client *elastic.Client
}

func (e esIndex) EnsureIndex(ctx context.Context) error {
	return e.client.EnsureIndex(ctx)
}

func (e esIndex) Bulk(ctx context.Context, docs []indexer.Document) ([]indexer.BulkResult, error) {
	payload := make([]elastic.Document, len(docs))
	for i, doc := range docs {
		payload[i] = elastic.Document{ID: doc.ID, URL: doc.URL, Title: doc.Title, Body: doc.Body}
	}
	items, err := e.client.Bulk(ctx, payload)
	if err != nil {
		return nil, err
	}
	results := make([]indexer.BulkResult, len(items))
	for i, item := range items {
		results[i] = indexer.BulkResult{ID: item.ID, OK: item.OK, Reason: item.Reason}
	}
	return results, nil
}
