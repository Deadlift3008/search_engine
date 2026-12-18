package elastic

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchBody(t *testing.T) {
	raw, err := searchBody("distributed systems", 0, 10)
	require.NoError(t, err)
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
	require.NoError(t, json.Unmarshal(raw, &body))
	assert.Equal(t, 0, body.From)
	assert.Equal(t, 10, body.Size)
	assert.Equal(t, "distributed systems", body.Query.MultiMatch.Query)
	assert.Equal(t, "best_fields", body.Query.MultiMatch.Type)
	assert.ElementsMatch(t, []string{"title^3", "body^1"}, body.Query.MultiMatch.Fields)
	assert.ElementsMatch(t, []string{"title", "url"}, body.Source)
}
