package elastic

import (
	"encoding/json"
	"testing"
)

func TestSearchBody(t *testing.T) {
	raw, err := searchBody("distributed systems", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		From   int      `json:"from"`
		Size   int      `json:"size"`
		Source []string `json:"_source"`
		Query  struct {
			MultiMatch struct {
				Query  string   `json:"query"`
				Fields []string `json:"fields"`
				Type   string   `json:"type"`
			} `json:"multi_match"`
		} `json:"query"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body.From != 0 || body.Size != 10 || body.Query.MultiMatch.Query != "distributed systems" {
		t.Fatalf("body = %+v", body)
	}
	if body.Query.MultiMatch.Type != "best_fields" {
		t.Fatalf("type = %s", body.Query.MultiMatch.Type)
	}
	fields := map[string]bool{}
	for _, field := range body.Query.MultiMatch.Fields {
		fields[field] = true
	}
	if !fields["title^3"] || !fields["body^1"] {
		t.Fatalf("fields = %v", body.Query.MultiMatch.Fields)
	}
	source := map[string]bool{}
	for _, field := range body.Source {
		source[field] = true
	}
	if !source["title"] || !source["url"] || source["body"] {
		t.Fatalf("source = %v", body.Source)
	}
}
