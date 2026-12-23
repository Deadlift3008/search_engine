package schema

import (
	"encoding/json"
	"testing"
)

func TestVersionAndPhysicalIndex(t *testing.T) {
	if Version != 1 {
		t.Fatalf("version = %d", Version)
	}
	if got := PhysicalIndex("wiki_pages"); got != "wiki_pages_v1" {
		t.Fatalf("physical index = %q", got)
	}
}

func TestMappingFields(t *testing.T) {
	raw, err := json.Marshal(Mapping(DefaultEmbeddingDims))
	if err != nil {
		t.Fatal(err)
	}
	var mapping struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &mapping); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"id":        "long",
		"url":       "keyword",
		"title":     "text",
		"h1":        "text",
		"h2":        "text",
		"h3":        "text",
		"body":      "text",
		"nav":       "text",
		"footer":    "text",
		"infobox":   "text",
		"navbox":    "text",
		"service":   "text",
		"embedding": "dense_vector",
	}
	if len(mapping.Properties) != len(want) {
		t.Fatalf("properties = %d, want %d", len(mapping.Properties), len(want))
	}
	for name, kind := range want {
		if mapping.Properties[name].Type != kind {
			t.Fatalf("%s type = %q, want %q", name, mapping.Properties[name].Type, kind)
		}
	}
}

func TestCreateIndexBody(t *testing.T) {
	raw, err := json.Marshal(CreateIndexBody("wiki_pages", Version, DefaultEmbeddingModel, DefaultEmbeddingDims))
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Aliases  map[string]any `json:"aliases"`
		Mappings struct {
			Meta struct {
				SchemaVersion  int    `json:"schema_version"`
				EmbeddingModel string `json:"embedding_model"`
				EmbeddingDims  int    `json:"embedding_dims"`
			} `json:"_meta"`
			Properties map[string]any `json:"properties"`
		} `json:"mappings"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body.Aliases["wiki_pages"]; !ok {
		t.Fatalf("aliases = %#v", body.Aliases)
	}
	if body.Mappings.Meta.SchemaVersion != 1 {
		t.Fatalf("schema_version = %d", body.Mappings.Meta.SchemaVersion)
	}
	if body.Mappings.Meta.EmbeddingModel != DefaultEmbeddingModel || body.Mappings.Meta.EmbeddingDims != DefaultEmbeddingDims {
		t.Fatalf("embedding meta = %+v", body.Mappings.Meta)
	}
	if len(body.Mappings.Properties) != 13 {
		t.Fatalf("properties = %d", len(body.Mappings.Properties))
	}
}

func TestMappingUsesConfiguredDims(t *testing.T) {
	raw, err := json.Marshal(Mapping(768))
	if err != nil {
		t.Fatal(err)
	}
	var mapping struct {
		Properties map[string]struct {
			Type string `json:"type"`
			Dims int    `json:"dims"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &mapping); err != nil {
		t.Fatal(err)
	}
	if mapping.Properties["embedding"].Dims != 768 {
		t.Fatalf("dims = %d", mapping.Properties["embedding"].Dims)
	}
}

func TestDocumentJSON(t *testing.T) {
	raw, err := json.Marshal(Document{
		ID:    7,
		URL:   "https://example.test/a",
		Title: "T",
		H1:    []string{"One"},
		H2:    []string{"Two", "Three"},
		H3:    []string{"Four"},
		Body:  "body",
	})
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"id", "url", "title", "h1", "h2", "h3", "body", "nav", "footer", "infobox", "navbox", "service"} {
		if _, ok := payload[name]; !ok {
			t.Fatalf("missing %s in %s", name, raw)
		}
	}
	h2, ok := payload["h2"].([]any)
	if !ok || len(h2) != 2 {
		t.Fatalf("h2 = %#v", payload["h2"])
	}
}
