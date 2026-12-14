package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	input := `
# comment
INDEX_NAME=wiki_pages
export SEARCH_HTTP_ADDR = ":8082"
`
	got, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if got["INDEX_NAME"] != "wiki_pages" || got["SEARCH_HTTP_ADDR"] != ":8082" {
		t.Fatalf("got %#v", got)
	}
}

func TestLoadEnvDoesNotOverrideProcess(t *testing.T) {
	t.Setenv("INDEX_NAME", "from-process")
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("INDEX_NAME=from-file\nSEARCH_HTTP_ADDR=:8082\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Unsetenv("SEARCH_HTTP_ADDR"); err != nil {
			t.Error(err)
		}
	})
	if err := LoadEnv(path); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("INDEX_NAME"); got != "from-process" {
		t.Fatalf("INDEX_NAME = %q", got)
	}
	if got := os.Getenv("SEARCH_HTTP_ADDR"); got != ":8082" {
		t.Fatalf("SEARCH_HTTP_ADDR = %q", got)
	}
}
