package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const (
	project     = "search-engine-e2e"
	esURL       = "http://localhost:19200"
	searchURL   = "http://localhost:18082"
	seedURL     = "https://en.wikipedia.org/wiki/Elasticsearch"
	pollTimeout = 3 * time.Minute
)

func TestStack(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatal("docker is required")
	}
	root := repoRoot(t)
	env := []string{
		"POSTGRES_PUBLISH=15433",
		"KAFKA_PUBLISH=19092",
		"ELASTICSEARCH_PUBLISH=19200",
		"CRAWLER_PUBLISH=18081",
		"SEARCH_PUBLISH=18082",
		"EMBEDDING_PUBLISH=15051",
		"CRAWL_DEPTH=1",
		"CRAWL_MAX_PAGES=5",
	}
	t.Cleanup(func() {
		cmd := compose(root, env, "down", "-v", "--remove-orphans")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Errorf("compose down: %v\n%s", err, out)
		}
	})

	up := compose(root, env, "up", "-d", "--build", "--wait")
	out, err := up.CombinedOutput()
	if err != nil {
		t.Fatalf("compose up: %v\n%s", err, out)
	}

	deadline := time.Now().Add(pollTimeout)
	var last error
	for time.Now().Before(deadline) {
		last = checkStack()
		if last == nil {
			return
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("stack not ready: %v", last)
}

func checkStack() error {
	count, err := indexCount()
	if err != nil {
		return err
	}
	if count < 2 {
		return fmt.Errorf("indexed documents = %d", count)
	}
	hits, err := search("elasticsearch", 0, 10)
	if err != nil {
		return err
	}
	if !hasSeed(hits) {
		return fmt.Errorf("seed missing in %#v", hits)
	}
	first, err := search("the", 0, 1)
	if err != nil {
		return err
	}
	second, err := search("the", 1, 1)
	if err != nil {
		return err
	}
	if len(first) != 1 || len(second) != 1 {
		return fmt.Errorf("pagination pages = %d and %d", len(first), len(second))
	}
	if first[0].URL == "" || second[0].URL == "" || first[0].URL == second[0].URL {
		return fmt.Errorf("pagination urls = %q and %q", first[0].URL, second[0].URL)
	}
	if err := seedEmbedding(); err != nil {
		return err
	}
	return semanticSearch()
}

func semanticSearch() error {
	raw := searchURL + "/semantic?q=" + "how+search+engines+work" + "&k=10"
	body, status, err := get(raw)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("semantic status %d: %s", status, body)
	}
	var payload struct {
		Hits []hit `json:"hits"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return err
	}
	if len(payload.Hits) == 0 {
		return fmt.Errorf("semantic hits are empty")
	}
	for i, row := range payload.Hits {
		if row.Title == "" || row.URL == "" {
			return fmt.Errorf("incomplete semantic hit %#v", row)
		}
		if i > 0 && payload.Hits[i-1].Score < row.Score {
			return fmt.Errorf("semantic scores are not descending")
		}
	}
	return nil
}

func seedEmbedding() error {
	payload := []byte(`{"size":1,"_source":["embedding"],"query":{"term":{"url":"` + seedURL + `"}}}`)
	body, status, err := post(esURL+"/wiki_pages/_search", payload)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("embedding search status %d: %s", status, body)
	}
	var parsed struct {
		Hits struct {
			Hits []struct {
				Source struct {
					Embedding []float64 `json:"embedding"`
				} `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return err
	}
	if len(parsed.Hits.Hits) != 1 {
		return fmt.Errorf("seed documents = %d", len(parsed.Hits.Hits))
	}
	if got := len(parsed.Hits.Hits[0].Source.Embedding); got != 384 {
		return fmt.Errorf("seed embedding dims = %d", got)
	}
	return nil
}

func indexCount() (int, error) {
	body, status, err := get(esURL + "/wiki_pages/_count")
	if err != nil {
		return 0, err
	}
	if status == http.StatusNotFound {
		return 0, fmt.Errorf("index is missing")
	}
	if status != http.StatusOK {
		return 0, fmt.Errorf("count status %d: %s", status, body)
	}
	var payload struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return 0, err
	}
	return payload.Count, nil
}

type hit struct {
	Title string  `json:"title"`
	URL   string  `json:"url"`
	Score float64 `json:"score"`
}

func search(query string, from, size int) ([]hit, error) {
	raw := fmt.Sprintf("%s/search?q=%s&from=%d&size=%d", searchURL, query, from, size)
	body, status, err := get(raw)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("search status %d: %s", status, body)
	}
	var payload struct {
		Hits []hit `json:"hits"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	for _, row := range payload.Hits {
		if row.Title == "" || row.URL == "" || row.Score == 0 {
			return nil, fmt.Errorf("incomplete hit %#v", row)
		}
	}
	return payload.Hits, nil
}

func hasSeed(hits []hit) bool {
	for _, row := range hits {
		if row.URL == seedURL {
			return true
		}
	}
	return false
}

func post(rawURL string, payload []byte) ([]byte, int, error) {
	req, err := http.NewRequest(http.MethodPost, rawURL, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}

func get(rawURL string) ([]byte, int, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(rawURL)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(wd)
}

func compose(root string, env []string, args ...string) *exec.Cmd {
	cmdArgs := append([]string{"compose", "-p", project, "-f", "docker-compose.yml"}, args...)
	cmd := exec.Command("docker", cmdArgs...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), env...)
	return cmd
}
