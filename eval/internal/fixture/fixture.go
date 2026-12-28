// Package fixture loads the labeled eval corpus.
package fixture

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Document is one page in the fixture.
type Document struct {
	ID    int64  `json:"id"`
	URL   string `json:"url"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

// Query is one labeled request.
type Query struct {
	Q        string   `json:"q"`
	Endpoint string   `json:"endpoint"`
	Relevant []string `json:"relevant"`
}

// Load reads docs.json and queries.json from dir.
func Load(dir string) ([]Document, []Query, error) {
	docs, err := readJSON[[]Document](filepath.Join(dir, "docs.json"))
	if err != nil {
		return nil, nil, err
	}
	queries, err := readJSON[[]Query](filepath.Join(dir, "queries.json"))
	if err != nil {
		return nil, nil, err
	}
	if len(docs) < 120 || len(docs) > 150 {
		return nil, nil, fmt.Errorf("fixture has %d documents, want 120 to 150", len(docs))
	}
	if len(queries) < 40 || len(queries) > 50 {
		return nil, nil, fmt.Errorf("fixture has %d queries, want 40 to 50", len(queries))
	}
	return docs, queries, nil
}

func readJSON[T any](path string) (T, error) {
	var zero T
	raw, err := os.ReadFile(path)
	if err != nil {
		return zero, err
	}
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		return zero, fmt.Errorf("%s: %w", path, err)
	}
	return value, nil
}
