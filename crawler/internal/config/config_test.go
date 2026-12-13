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
CRAWL_DEPTH=1
export CRAWL_MAX_PAGES = "100"
CRAWL_SEED_URL='https://en.wikipedia.org/wiki/Elasticsearch'

CRAWL_WORKERS=4
`
	got, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"CRAWL_DEPTH":     "1",
		"CRAWL_MAX_PAGES": "100",
		"CRAWL_SEED_URL":  "https://en.wikipedia.org/wiki/Elasticsearch",
		"CRAWL_WORKERS":   "4",
	}
	if len(got) != len(want) {
		t.Fatalf("got %#v", got)
	}
	for key, value := range want {
		if got[key] != value {
			t.Fatalf("%s = %q, want %q", key, got[key], value)
		}
	}
}

func TestParseInvalidLine(t *testing.T) {
	if _, err := Parse(strings.NewReader("NOT_A_PAIR\n")); err == nil {
		t.Fatal("expected error")
	}
}

func TestLoadEnvMissingFile(t *testing.T) {
	if err := LoadEnv(filepath.Join(t.TempDir(), "missing.env")); err != nil {
		t.Fatal(err)
	}
}

func TestLoadEnvDoesNotOverrideProcess(t *testing.T) {
	t.Setenv("CRAWL_DEPTH", "9")
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("CRAWL_DEPTH=1\nCRAWL_WORKERS=3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Unsetenv("CRAWL_WORKERS"); err != nil {
			t.Error(err)
		}
	})

	if err := LoadEnv(path); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("CRAWL_DEPTH"); got != "9" {
		t.Fatalf("CRAWL_DEPTH = %q, want process value", got)
	}
	if got := os.Getenv("CRAWL_WORKERS"); got != "3" {
		t.Fatalf("CRAWL_WORKERS = %q", got)
	}
}

func TestLookupInt(t *testing.T) {
	t.Setenv("CRAWL_DEPTH", "0")
	n, ok, err := LookupInt("CRAWL_DEPTH")
	if err != nil || !ok || n != 0 {
		t.Fatalf("n=%d ok=%v err=%v", n, ok, err)
	}

	t.Setenv("CRAWL_DEPTH", "")
	if _, ok, err := LookupInt("CRAWL_DEPTH"); err != nil || ok {
		t.Fatalf("empty value ok=%v err=%v", ok, err)
	}

	if err := os.Unsetenv("CRAWL_MISSING"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := LookupInt("CRAWL_MISSING"); err != nil || ok {
		t.Fatalf("missing ok=%v err=%v", ok, err)
	}

	t.Setenv("CRAWL_DEPTH", "nope")
	if _, _, err := LookupInt("CRAWL_DEPTH"); err == nil {
		t.Fatal("expected parse error")
	}
}
