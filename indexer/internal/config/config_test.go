package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	input := `
# comment
INDEX_BATCH_SIZE=100
export INDEX_LEASE = "5m"
INDEX_NAME='wiki_pages'

INDEX_WORKERS=4
`
	got, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"INDEX_BATCH_SIZE": "100",
		"INDEX_LEASE":      "5m",
		"INDEX_NAME":       "wiki_pages",
		"INDEX_WORKERS":    "4",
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
	t.Setenv("INDEX_WORKERS", "9")
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("INDEX_WORKERS=1\nINDEX_BATCH_SIZE=3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Unsetenv("INDEX_BATCH_SIZE"); err != nil {
			t.Error(err)
		}
	})

	if err := LoadEnv(path); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("INDEX_WORKERS"); got != "9" {
		t.Fatalf("INDEX_WORKERS = %q, want process value", got)
	}
	if got := os.Getenv("INDEX_BATCH_SIZE"); got != "3" {
		t.Fatalf("INDEX_BATCH_SIZE = %q", got)
	}
}

func TestLookupDuration(t *testing.T) {
	t.Setenv("INDEX_LEASE", "5m")
	d, ok, err := LookupDuration("INDEX_LEASE")
	if err != nil || !ok || d != 5*time.Minute {
		t.Fatalf("d=%s ok=%v err=%v", d, ok, err)
	}

	t.Setenv("INDEX_LEASE", "nope")
	if _, _, err := LookupDuration("INDEX_LEASE"); err == nil {
		t.Fatal("expected parse error")
	}
}
