package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"search_engine/eval/internal/compare"
	"search_engine/eval/internal/configset"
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
	configs, err := configset.Load(configPath())
	if err != nil {
		return err
	}
	parallel, err := parallelLimit()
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

	runs := make([]compare.Run, len(configs))
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	errCh := make(chan error, len(configs))
	stamp := strconv.FormatInt(time.Now().UnixNano(), 10)
	for i, cfg := range configs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			one := settings
			one.Overrides = cfg.Env()
			one.Alias = "wiki_eval_" + stamp + "_" + aliasName(cfg.Name)
			report, err := runner.Evaluate(ctx, one, indexed, queries)
			if err != nil {
				errCh <- fmt.Errorf("%s: %w", cfg.Name, err)
				return
			}
			runs[i] = compare.Run{
				Name:     cfg.Name,
				Params:   report.Params,
				Search:   report.Search,
				Semantic: report.Semantic,
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			return err
		}
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(compare.Build(len(docs), len(queries), runs))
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

func configPath() string {
	if len(os.Args) > 1 && strings.TrimSpace(os.Args[1]) != "" {
		return os.Args[1]
	}
	if value := strings.TrimSpace(os.Getenv("EVAL_CONFIGS")); value != "" {
		return value
	}
	dir := runner.FixtureDir()
	return filepath.Join(dir, "configs.json")
}

func parallelLimit() (int, error) {
	raw := strings.TrimSpace(os.Getenv("EVAL_PARALLEL"))
	if raw == "" {
		return 2, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("EVAL_PARALLEL must be positive")
	}
	return n, nil
}

func aliasName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('_')
	}
	if b.Len() == 0 {
		return "cfg"
	}
	return b.String()
}
