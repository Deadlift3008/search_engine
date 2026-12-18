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

	"github.com/labstack/echo/v4"

	"search_engine/searchapi/internal/config"
	"search_engine/searchapi/internal/elastic"
	"search_engine/searchapi/internal/embedding"
	"search_engine/searchapi/internal/httpapi"
)

const defaultEmbeddingDims = 384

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
	embedAddr, ok := config.LookupString("EMBEDDING_ADDR")
	if !ok {
		return errors.New("EMBEDDING_ADDR is required")
	}
	embedDims := defaultEmbeddingDims
	if n, found, err := config.LookupInt("EMBEDDING_DIMS"); err != nil {
		return err
	} else if found {
		if n < 1 {
			return errors.New("EMBEDDING_DIMS must be positive")
		}
		embedDims = n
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
	client, err = client.WithDims(embedDims)
	if err != nil {
		return err
	}
	embedder, err := embedding.New(embedAddr, embedDims)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := embedder.Close(); cerr != nil {
			log.Printf("embedding close: %v", cerr)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.SetPrefix("searchapi: ")
	log.Printf("waiting for ready alias %s elasticsearch=%s embedding=%s dims=%d", indexName, esURL, embedAddr, embedDims)
	if err := client.WaitAliasReady(ctx, time.Minute, 200*time.Millisecond); err != nil {
		return err
	}
	log.Printf("listening %s elasticsearch=%s embedding=%s index=%s", addr, esURL, embedAddr, indexName)
	e := httpapi.New(engine{client: client}, embedder, engine{client: client})
	e.Server.ReadHeaderTimeout = 5 * time.Second
	e.Server.BaseContext = func(net.Listener) context.Context { return ctx }
	return serve(ctx, stop, e, addr)
}

func serve(ctx context.Context, stop context.CancelFunc, e *echo.Echo, addr string) error {
	errCh := make(chan error, 1)
	go func() {
		err := e.Start(addr)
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
	return e.Shutdown(shutCtx)
}

type engine struct {
	client *elastic.Client
}

func (e engine) Search(ctx context.Context, query string, from, size int) ([]httpapi.Hit, error) {
	rows, err := e.client.Search(ctx, query, from, size)
	if err != nil {
		return nil, err
	}
	return hitsOf(rows), nil
}

func (e engine) KNN(ctx context.Context, vector []float32, k int) ([]httpapi.Hit, error) {
	rows, err := e.client.KNN(ctx, vector, k)
	if err != nil {
		return nil, err
	}
	return hitsOf(rows), nil
}

func hitsOf(rows []elastic.Hit) []httpapi.Hit {
	hits := make([]httpapi.Hit, len(rows))
	for i, row := range rows {
		hits[i] = httpapi.Hit{Title: row.Title, URL: row.URL, Score: row.Score}
	}
	return hits
}
