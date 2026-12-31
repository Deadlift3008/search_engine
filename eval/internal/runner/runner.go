// Package runner indexes the fixture, starts searchapi and scores queries.
package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"search_engine/eval/internal/embed"
	"search_engine/eval/internal/fixture"
	"search_engine/eval/internal/index"
	"search_engine/eval/internal/quality"
)

// Endpoint holds quality and latency for one HTTP route.
type Endpoint struct {
	Recall   float64 `json:"recall"`
	HitRate  float64 `json:"hit_rate"`
	MRR      float64 `json:"mrr"`
	NDCG     float64 `json:"ndcg"`
	P50MS    float64 `json:"p50_ms"`
	P95MS    float64 `json:"p95_ms"`
	Requests int     `json:"requests"`
	Errors   int     `json:"errors"`
	Empty    int     `json:"empty"`
}

// Report is the result of one fixture run.
type Report struct {
	Params   map[string]any `json:"params"`
	Docs     int            `json:"docs"`
	Queries  int            `json:"queries"`
	Search   Endpoint       `json:"search"`
	Semantic Endpoint       `json:"semantic"`
}

// Settings are the shared addresses and optional SEARCH_* overrides.
type Settings struct {
	ESURL     string
	EmbedAddr string
	Dims      int
	Overrides map[string]string
	Alias     string
}

// FixtureDir finds testdata next to the eval module or the repo root.
func FixtureDir() string {
	if _, err := os.Stat(filepath.Join("testdata", "docs.json")); err == nil {
		return "testdata"
	}
	if _, err := os.Stat(filepath.Join("eval", "testdata", "docs.json")); err == nil {
		return filepath.Join("eval", "testdata")
	}
	return "testdata"
}

// EmbedDocs computes one vector per fixture document.
func EmbedDocs(ctx context.Context, embedder *embed.Client, docs []fixture.Document) ([]index.Document, error) {
	indexed := make([]index.Document, 0, len(docs))
	for _, doc := range docs {
		vector, err := embedder.Embed(ctx, strings.TrimSpace(doc.Title+"\n"+doc.Body))
		if err != nil {
			return nil, fmt.Errorf("embed %s: %w", doc.URL, err)
		}
		indexed = append(indexed, index.Document{
			ID:        doc.ID,
			URL:       doc.URL,
			Title:     doc.Title,
			Body:      doc.Body,
			Embedding: vector,
		})
	}
	return indexed, nil
}

var apiStartMu sync.Mutex

// Evaluate indexes docs, starts searchapi with settings and scores queries.
func Evaluate(ctx context.Context, settings Settings, docs []index.Document, queries []fixture.Query) (Report, error) {
	alias := settings.Alias
	if alias == "" {
		alias = "wiki_eval_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	physical := alias + "_v1"
	store, err := index.New(settings.ESURL, physical, alias, settings.Dims)
	if err != nil {
		return Report{}, err
	}
	defer func() {
		if derr := store.Delete(context.Background()); derr != nil {
			fmt.Fprintf(os.Stderr, "delete index: %v\n", derr)
		}
	}()
	if err := store.Create(ctx, docs); err != nil {
		return Report{}, err
	}

	apiStartMu.Lock()
	addr, err := freeAddr()
	if err != nil {
		apiStartMu.Unlock()
		return Report{}, err
	}
	stop, err := startSearchAPI(alias, addr, settings)
	if err != nil {
		apiStartMu.Unlock()
		return Report{}, err
	}
	base := "http://" + addr
	readyErr := waitReady(base)
	apiStartMu.Unlock()
	defer stop()
	if readyErr != nil {
		return Report{}, readyErr
	}
	return score(base, settings, docs, queries)
}

func score(base string, settings Settings, docs []index.Document, queries []fixture.Query) (Report, error) {
	searchScores := make([]quality.Scores, 0)
	semanticScores := make([]quality.Scores, 0)
	searchLat := make([]float64, 0)
	semanticLat := make([]float64, 0)
	var searchErr, semanticErr, searchEmpty, semanticEmpty int

	client := &http.Client{Timeout: 30 * time.Second}
	for _, query := range queries {
		hits, status, took, err := runQuery(client, base, query)
		if err != nil {
			return Report{}, err
		}
		ms := float64(took) / float64(time.Millisecond)
		item := quality.Evaluate(hits, query.Relevant, len(hits))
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
			searchScores = append(searchScores, item)
		case "semantic":
			semanticLat = append(semanticLat, ms)
			if status != http.StatusOK {
				semanticErr++
				continue
			}
			if len(hits) == 0 {
				semanticEmpty++
			}
			semanticScores = append(semanticScores, item)
		default:
			return Report{}, fmt.Errorf("unknown endpoint %q", query.Endpoint)
		}
	}
	return Report{
		Params:   currentParams(settings),
		Docs:     len(docs),
		Queries:  len(queries),
		Search:   endpointReport(searchScores, searchLat, searchErr, searchEmpty),
		Semantic: endpointReport(semanticScores, semanticLat, semanticErr, semanticEmpty),
	}, nil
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

func startSearchAPI(alias, addr string, settings Settings) (func(), error) {
	dir, err := searchAPIDir()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("go", "run", "./cmd/searchapi")
	cmd.Dir = dir
	cmd.Env = childEnv(alias, addr, settings)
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

func childEnv(alias, addr string, settings Settings) []string {
	env := os.Environ()
	set := func(key, value string) {
		env = append(env, key+"="+value)
	}
	for key, value := range settings.Overrides {
		set(key, value)
	}
	set("GOTOOLCHAIN", "local")
	set("ELASTICSEARCH_URL", settings.ESURL)
	set("EMBEDDING_ADDR", settings.EmbedAddr)
	set("EMBEDDING_DIMS", strconv.Itoa(settings.Dims))
	set("INDEX_NAME", alias)
	set("SEARCH_HTTP_ADDR", addr)
	maxK := lookupInt(settings, "SEARCH_MAX_K", 100)
	candidates := lookupInt(settings, "SEARCH_NUM_CANDIDATES", 100)
	if candidates < maxK {
		set("SEARCH_MAX_K", strconv.Itoa(candidates))
		if lookupInt(settings, "SEARCH_DEFAULT_K", 10) > candidates {
			set("SEARCH_DEFAULT_K", strconv.Itoa(candidates))
		}
	}
	maxSize := lookupInt(settings, "SEARCH_MAX_SIZE", 100)
	if lookupInt(settings, "SEARCH_DEFAULT_SIZE", 10) > maxSize {
		set("SEARCH_DEFAULT_SIZE", strconv.Itoa(maxSize))
	}
	return env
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

func currentParams(settings Settings) map[string]any {
	model := strings.TrimSpace(os.Getenv("EMBEDDING_MODEL"))
	if model == "" {
		model = "all-MiniLM-L6-v2"
	}
	maxK := lookupInt(settings, "SEARCH_MAX_K", 100)
	candidates := lookupInt(settings, "SEARCH_NUM_CANDIDATES", 100)
	defaultK := lookupInt(settings, "SEARCH_DEFAULT_K", 10)
	if candidates < maxK {
		maxK = candidates
		if defaultK > maxK {
			defaultK = maxK
		}
	}
	maxSize := lookupInt(settings, "SEARCH_MAX_SIZE", 100)
	defaultSize := lookupInt(settings, "SEARCH_DEFAULT_SIZE", 10)
	if defaultSize > maxSize {
		defaultSize = maxSize
	}
	return map[string]any{
		"SEARCH_TITLE_BOOST":    lookupFloat(settings, "SEARCH_TITLE_BOOST", 3),
		"SEARCH_BODY_BOOST":     lookupFloat(settings, "SEARCH_BODY_BOOST", 1),
		"SEARCH_NUM_CANDIDATES": candidates,
		"SEARCH_DEFAULT_SIZE":   defaultSize,
		"SEARCH_DEFAULT_K":      defaultK,
		"SEARCH_MAX_SIZE":       maxSize,
		"SEARCH_MAX_K":          maxK,
		"EMBEDDING_MODEL":       model,
		"EMBEDDING_DIMS":        settings.Dims,
	}
}

func lookupRaw(settings Settings, key string) string {
	if settings.Overrides != nil {
		if value, ok := settings.Overrides[key]; ok {
			return strings.TrimSpace(value)
		}
	}
	return strings.TrimSpace(os.Getenv(key))
}

func lookupInt(settings Settings, key string, fallback int) int {
	raw := lookupRaw(settings, key)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return n
}

func lookupFloat(settings Settings, key string, fallback float64) float64 {
	raw := lookupRaw(settings, key)
	if raw == "" {
		return fallback
	}
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return fallback
	}
	return n
}

func endpointReport(scores []quality.Scores, latency []float64, errors, empty int) Endpoint {
	mean := quality.Mean(scores)
	return Endpoint{
		Recall:   mean.Recall,
		HitRate:  mean.HitRate,
		MRR:      mean.MRR,
		NDCG:     mean.NDCG,
		P50MS:    percentile(latency, 50),
		P95MS:    percentile(latency, 95),
		Requests: len(latency),
		Errors:   errors,
		Empty:    empty,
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
