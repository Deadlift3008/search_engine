package configset

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadAndEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), "configs.json")
	raw := `[
  {"name":"base","SEARCH_TITLE_BOOST":"3"},
  {"name":"flat-title","SEARCH_TITLE_BOOST":"1","SEARCH_BODY_BOOST":""}
]`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	configs, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(configs) != 2 || configs[0].Name != "base" || configs[1].Name != "flat-title" {
		t.Fatalf("configs = %+v", configs)
	}
	env := configs[1].Env()
	if env["SEARCH_TITLE_BOOST"] != "1" {
		t.Fatalf("env = %#v", env)
	}
	if _, ok := env["SEARCH_BODY_BOOST"]; ok {
		t.Fatalf("empty boost should stay unset: %#v", env)
	}
}

func TestLoadRejectsDuplicateName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "configs.json")
	if err := os.WriteFile(path, []byte(`[{"name":"base"},{"name":"base"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected duplicate name error")
	}
}
