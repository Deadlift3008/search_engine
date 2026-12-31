package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"

	"search_engine/eval/internal/embed"
	"search_engine/eval/internal/fixture"
	"search_engine/eval/internal/runner"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	settings, err := loadSettings()
	if err != nil {
		return err
	}
	docs, queries, err := fixture.Load(runner.FixtureDir())
	if err != nil {
		return err
	}
	embedder, err := embed.New(settings.EmbedAddr, settings.Dims)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := embedder.Close(); cerr != nil {
			log.Printf("embedding close: %v", cerr)
		}
	}()
	ctx := context.Background()
	indexed, err := runner.EmbedDocs(ctx, embedder, docs)
	if err != nil {
		return err
	}
	report, err := runner.Evaluate(ctx, settings, indexed, queries)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}

func loadSettings() (runner.Settings, error) {
	esURL := strings.TrimSpace(os.Getenv("ELASTICSEARCH_URL"))
	if esURL == "" {
		return runner.Settings{}, fmt.Errorf("ELASTICSEARCH_URL is required")
	}
	embedAddr := strings.TrimSpace(os.Getenv("EMBEDDING_ADDR"))
	if embedAddr == "" {
		return runner.Settings{}, fmt.Errorf("EMBEDDING_ADDR is required")
	}
	dims := 384
	if raw := strings.TrimSpace(os.Getenv("EMBEDDING_DIMS")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return runner.Settings{}, fmt.Errorf("EMBEDDING_DIMS must be positive")
		}
		dims = n
	}
	return runner.Settings{ESURL: esURL, EmbedAddr: embedAddr, Dims: dims}, nil
}
