package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"search_engine/eval/internal/embed"
	"search_engine/eval/internal/fixture"
	"search_engine/eval/internal/index"
	"search_engine/eval/internal/quality"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	esURL := strings.TrimSpace(os.Getenv("ELASTICSEARCH_URL"))
	if esURL == "" {
		return fmt.Errorf("ELASTICSEARCH_URL is required")
	}
	embedAddr := strings.TrimSpace(os.Getenv("EMBEDDING_ADDR"))
	if embedAddr == "" {
		return fmt.Errorf("EMBEDDING_ADDR is required")
	}
	dims := 384
	if raw := strings.TrimSpace(os.Getenv("EMBEDDING_DIMS")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return fmt.Errorf("EMBEDDING_DIMS must be positive")
		}
		dims = n
	}

	docs, queries, err := fixture.Load(fixtureDir())
	if err != nil {
		return err
	}

	embedder, err := embed.New(embedAddr, dims)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := embedder.Close(); cerr != nil {
			log.Printf("embedding close: %v", cerr)
		}
	}()

	stamp := strconv.FormatInt(time.Now().UnixNano(), 10)
	alias := "wiki_eval_" + stamp
	physical := alias + "_v1"
	store, err := index.New(esURL, physical, alias, dims)
	if err != nil {
		return err
	}
	ctx := context.Background()
	defer func() {
		if derr := store.Delete(context.Background()); derr != nil {
			log.Printf("delete index: %v", derr)
		}
	}()

	indexed := make([]index.Document, 0, len(docs))
	for _, doc := range docs {
		vector, err := embedder.Embed(ctx, strings.TrimSpace(doc.Title+"\n"+doc.Body))
		if err != nil {
			return fmt.Errorf("embed %s: %w", doc.URL, err)
		}
		indexed = append(indexed, index.Document{
			ID:        doc.ID,
			URL:       doc.URL,
			Title:     doc.Title,
			Body:      doc.Body,
			Embedding: vector,
		})
	}
	if err := store.Create(ctx, indexed); err != nil {
		return err
	}

	addr, err := freeAddr()
	if err != nil {
		return err
	}
	stop, err := startSearchAPI(alias, addr, esURL, embedAddr, dims)
	if err != nil {
		return err
	}
	defer stop()

	base := "http://" + addr
	if err := waitReady(base); err != nil {
		return err
	}

	searchScores := make([]quality.Scores, 0)
	semanticScores := make([]quality.Scores, 0)
	searchLat := make([]float64, 0)
	semanticLat := make([]float64, 0)
	var searchErr, semanticErr, searchEmpty, semanticEmpty int

	client := &http.Client{Timeout: 30 * time.Second}
	for _, query := range queries {
		hits, status, took, err := runQuery(client, base, query)
		if err != nil {
			return err
		}
		ms := float64(took) / float64(time.Millisecond)
		score := quality.Evaluate(hits, query.Relevant, len(hits))
		switch query.Endpoint {
		case "search":
			searchLat = append(searchLat, ms)
			if status != http.StatusOK {
				searchErr++
				continue
			}
			if len(hits) == 0 {
				searchEmpty++
			}
			searchScores = append(searchScores, score)
		case "semantic":
			semanticLat = append(semanticLat, ms)
			if status != http.StatusOK {
				semanticErr++
				continue
			}
			if len(hits) == 0 {
				semanticEmpty++
			}
			semanticScores = append(semanticScores, score)
		default:
			return fmt.Errorf("unknown endpoint %q", query.Endpoint)
		}
	}

	report := map[string]any{
		"params":   currentParams(dims),
		"docs":     len(docs),
		"queries":  len(queries),
		"search":   endpointReport(searchScores, searchLat, searchErr, searchEmpty),
		"semantic": endpointReport(semanticScores, semanticLat, semanticErr, semanticEmpty),
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}

func fixtureDir() string {
	if _, err := os.Stat(filepath.Join("testdata", "docs.json")); err == nil {
		return "testdata"
	}
	if _, err := os.Stat(filepath.Join("eval", "testdata", "docs.json")); err == nil {
		return filepath.Join("eval", "testdata")
	}
	return "testdata"
}

func freeAddr() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		return "", err
	}
	return addr, nil
}

func startSearchAPI(alias, addr, esURL, embedAddr string, dims int) (func(), error) {
	dir, err := searchAPIDir()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("go", "run", "./cmd/searchapi")
	cmd.Dir = dir
	cmd.Env = childEnv(alias, addr, esURL, embedAddr, dims)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start searchapi: %w", err)
	}
	return func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	}, nil
}

func searchAPIDir() (string, error) {
	candidates := []string{"../searchapi", "searchapi"}
	for _, dir := range candidates {
		if _, err := os.Stat(filepath.Join(dir, "cmd", "searchapi")); err == nil {
			return dir, nil
		}
	}
	return "", fmt.Errorf("searchapi module not found")
}

func childEnv(alias, addr, esURL, embedAddr string, dims int) []string {
	env := os.Environ()
	set := func(key, value string) {
		env = append(env, key+"="+value)
	}
	set("GOTOOLCHAIN", "local")
	set("ELASTICSEARCH_URL", esURL)
	set("EMBEDDING_ADDR", embedAddr)
	set("EMBEDDING_DIMS", strconv.Itoa(dims))
	set("INDEX_NAME", alias)
	set("SEARCH_HTTP_ADDR", addr)
	maxK := envInt("SEARCH_MAX_K", 100)
	candidates := envInt("SEARCH_NUM_CANDIDATES", 100)
	if candidates < maxK {
		set("SEARCH_MAX_K", strconv.Itoa(candidates))
		if envInt("SEARCH_DEFAULT_K", 10) > candidates {
			set("SEARCH_DEFAULT_K", strconv.Itoa(candidates))
		}
	}
	maxSize := envInt("SEARCH_MAX_SIZE", 100)
	if envInt("SEARCH_DEFAULT_SIZE", 10) > maxSize {
		set("SEARCH_DEFAULT_SIZE", strconv.Itoa(maxSize))
	}
	return env
}

func envInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return n
}

func waitReady(base string) error {
	deadline := time.Now().Add(2 * time.Minute)
	var last error
	for time.Now().Before(deadline) {
		resp, err := http.Get(base + "/metrics")
		if err != nil {
			last = err
			time.Sleep(200 * time.Millisecond)
			continue
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return nil
		}
		last = fmt.Errorf("metrics status %d", resp.StatusCode)
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("searchapi is not ready: %w", last)
}

func runQuery(client *http.Client, base string, query fixture.Query) ([]string, int, time.Duration, error) {
	path := "/search"
	if query.Endpoint == "semantic" {
		path = "/semantic"
	}
	raw := base + path + "?q=" + url.QueryEscape(query.Q)
	start := time.Now()
	resp, err := client.Get(raw)
	took := time.Since(start)
	if err != nil {
		return nil, 0, took, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, took, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, took, nil
	}
	var payload struct {
		Hits []struct {
			URL string `json:"url"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, resp.StatusCode, took, err
	}
	urls := make([]string, len(payload.Hits))
	for i, hit := range payload.Hits {
		urls[i] = hit.URL
	}
	return urls, resp.StatusCode, took, nil
}

func currentParams(dims int) map[string]any {
	model := strings.TrimSpace(os.Getenv("EMBEDDING_MODEL"))
	if model == "" {
		model = "all-MiniLM-L6-v2"
	}
	return map[string]any{
		"SEARCH_TITLE_BOOST":    envFloat("SEARCH_TITLE_BOOST", 3),
		"SEARCH_BODY_BOOST":     envFloat("SEARCH_BODY_BOOST", 1),
		"SEARCH_NUM_CANDIDATES": envInt("SEARCH_NUM_CANDIDATES", 100),
		"SEARCH_DEFAULT_SIZE":   envInt("SEARCH_DEFAULT_SIZE", 10),
		"SEARCH_DEFAULT_K":      envInt("SEARCH_DEFAULT_K", 10),
		"SEARCH_MAX_SIZE":       envInt("SEARCH_MAX_SIZE", 100),
		"SEARCH_MAX_K":          envInt("SEARCH_MAX_K", 100),
		"EMBEDDING_MODEL":       model,
		"EMBEDDING_DIMS":        dims,
	}
}

func envFloat(key string, fallback float64) float64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return fallback
	}
	return n
}

func endpointReport(scores []quality.Scores, latency []float64, errors, empty int) map[string]any {
	mean := quality.Mean(scores)
	return map[string]any{
		"recall":   mean.Recall,
		"hit_rate": mean.HitRate,
		"mrr":      mean.MRR,
		"ndcg":     mean.NDCG,
		"p50_ms":   percentile(latency, 50),
		"p95_ms":   percentile(latency, 95),
		"requests": len(latency),
		"errors":   errors,
		"empty":    empty,
	}
}

func percentile(samples []float64, p int) float64 {
	if len(samples) == 0 {
		return 0
	}
	ordered := append([]float64(nil), samples...)
	sort.Float64s(ordered)
	rank := (p*len(ordered) + 99) / 100
	if rank < 1 {
		rank = 1
	}
	if rank > len(ordered) {
		rank = len(ordered)
	}
	return ordered[rank-1]
}
