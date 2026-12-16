// Package schema is the Elasticsearch document schema and index mapping.
package schema

import "strconv"

// Version is the schema written into a new physical index.
const Version = 1

// EmbeddingDims is the width of an all-MiniLM-L6-v2 vector.
const EmbeddingDims = 384

// Document is one page stored in the index.
type Document struct {
	ID        int64     `json:"id"`
	URL       string    `json:"url"`
	Title     string    `json:"title"`
	H1        []string  `json:"h1"`
	H2        []string  `json:"h2"`
	H3        []string  `json:"h3"`
	Body      string    `json:"body"`
	Nav       string    `json:"nav"`
	Footer    string    `json:"footer"`
	Infobox   string    `json:"infobox"`
	Navbox    string    `json:"navbox"`
	Service   string    `json:"service"`
	Embedding []float32 `json:"embedding,omitempty"`
}

// PhysicalIndex returns the versioned index name for alias.
func PhysicalIndex(alias string) string {
	return PhysicalIndexVersion(alias, Version)
}

// PhysicalIndexVersion returns the physical index name for alias and version.
func PhysicalIndexVersion(alias string, version int) string {
	return alias + "_v" + strconv.Itoa(version)
}

// Mapping returns the index properties for the current schema.
func Mapping() map[string]any {
	properties := make(map[string]any, len(fields)+1)
	for _, field := range fields {
		properties[field.name] = map[string]string{"type": field.kind}
	}
	properties["embedding"] = map[string]any{
		"type":       "dense_vector",
		"dims":       EmbeddingDims,
		"index":      true,
		"similarity": "cosine",
	}
	return map[string]any{"properties": properties}
}

// CreateIndexBody returns the body that creates a physical index of version.
// When alias is not empty, the new index receives that alias.
func CreateIndexBody(alias string, version int) map[string]any {
	body := map[string]any{
		"mappings": map[string]any{
			"_meta": map[string]any{
				"schema_version": version,
			},
			"properties": Mapping()["properties"],
		},
	}
	if alias != "" {
		body["aliases"] = map[string]any{alias: map[string]any{}}
	}
	return body
}

type field struct {
	name string
	kind string
}

var fields = []field{
	{name: "id", kind: "long"},
	{name: "url", kind: "keyword"},
	{name: "title", kind: "text"},
	{name: "h1", kind: "text"},
	{name: "h2", kind: "text"},
	{name: "h3", kind: "text"},
	{name: "body", kind: "text"},
	{name: "nav", kind: "text"},
	{name: "footer", kind: "text"},
	{name: "infobox", kind: "text"},
	{name: "navbox", kind: "text"},
	{name: "service", kind: "text"},
}
