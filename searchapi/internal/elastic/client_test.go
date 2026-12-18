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

func TestKNNBody(t *testing.T) {
	vector := make([]float32, EmbeddingDims)
	vector[0] = 0.25
	raw, err := knnBody(vector, 10)
	require.NoError(t, err)
	var body struct {
		Size   int      `json:"size"`
		Source []string `json:"_source"`
		KNN    struct {
			Field         string    `json:"field"`
			QueryVector   []float32 `json:"query_vector"`
			K             int       `json:"k"`
			NumCandidates int       `json:"num_candidates"`
		} `json:"knn"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	assert.Equal(t, 10, body.Size)
	assert.Equal(t, "embedding", body.KNN.Field)
	assert.Len(t, body.KNN.QueryVector, 384)
	assert.Equal(t, float32(0.25), body.KNN.QueryVector[0])
	assert.Equal(t, 10, body.KNN.K)
	assert.Equal(t, 100, body.KNN.NumCandidates)
	assert.ElementsMatch(t, []string{"title", "url"}, body.Source)
}
