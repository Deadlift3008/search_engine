package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"search_engine/searchapi/internal/config"
	"search_engine/searchapi/internal/elastic"
	"search_engine/searchapi/internal/httpapi"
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
	esURL, ok := config.LookupString("ELASTICSEARCH_URL")
	if !ok {
		return errors.New("ELASTICSEARCH_URL is required")
	}
	indexName := "wiki_pages"
	if value, found := config.LookupString("INDEX_NAME"); found {
		indexName = value
	}
	addr := ":8082"
	if value, found := config.LookupString("SEARCH_HTTP_ADDR"); found {
		addr = value
	}
	client, err := elastic.New(esURL, indexName)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := &http.Server{
		Addr:              addr,
		Handler:           httpapi.NewHandler(engine{client: client}),
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	errCh := make(chan error, 1)
	go func() {
		err := srv.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			stop()
		}
	}()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutCtx)
}

type engine struct {
	client *elastic.Client
}

func (e engine) Search(ctx context.Context, query string, from, size int) ([]httpapi.Hit, error) {
	rows, err := e.client.Search(ctx, query, from, size)
	if err != nil {
		return nil, err
	}
	hits := make([]httpapi.Hit, len(rows))
	for i, row := range rows {
		hits[i] = httpapi.Hit{Title: row.Title, URL: row.URL, Score: row.Score}
	}
	return hits, nil
}
