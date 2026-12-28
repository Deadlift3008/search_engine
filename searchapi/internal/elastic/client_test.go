package elastic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchBody(t *testing.T) {
	raw, err := searchBody("distributed systems", 0, 10, defaultTitleBoost, defaultBodyBoost)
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

func TestSearchBodyUsesConfiguredBoosts(t *testing.T) {
	raw, err := searchBody("distributed systems", 0, 10, 2.5, 0.5)
	require.NoError(t, err)
	var body struct {
		Query struct {
			MultiMatch struct {
				Fields []string `json:"fields"`
			} `json:"multi_match"`
		} `json:"query"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	assert.ElementsMatch(t, []string{"title^2.5", "body^0.5"}, body.Query.MultiMatch.Fields)
}

func TestPutAlias(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/_aliases" {
			http.NotFound(w, r)
			return
		}
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"alias":"wiki_eval"`)
		assert.Contains(t, string(raw), `"index":"wiki_eval_v1"`)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	client, err := New(server.URL, "wiki_eval_v1")
	require.NoError(t, err)
	require.NoError(t, client.PutAlias(context.Background(), "wiki_eval"))
}

func TestReadyAlias(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_alias/wiki_pages":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"wiki_pages_v1":{"aliases":{"wiki_pages":{}}}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/wiki_pages_v1/_refresh":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/_cluster/health/wiki_pages_v1":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"status":"yellow","timed_out":false}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	client, err := New(server.URL, "wiki_pages")
	require.NoError(t, err)
	require.NoError(t, client.ReadyAlias(context.Background()))
}

func TestReadyAliasMissing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)

	client, err := New(server.URL, "wiki_pages")
	require.NoError(t, err)
	err = client.WaitAliasReady(context.Background(), 20*time.Millisecond, 5*time.Millisecond)
	require.Error(t, err)
}

func TestWaitAliasReadyLive(t *testing.T) {
	esURL := os.Getenv("ELASTICSEARCH_URL")
	if esURL == "" {
		t.Skip("ELASTICSEARCH_URL is not set")
	}
	alias := "wiki_pages_searchapi_ready_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	physical := alias + "_v1"
	client, err := New(esURL, alias)
	require.NoError(t, err)
	t.Cleanup(func() {
		req, err := http.NewRequest(http.MethodDelete, esURL+"/"+physical, nil)
		require.NoError(t, err)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_, _ = io.Copy(io.Discard, resp.Body)
		require.NoError(t, resp.Body.Close())
	})

	err = client.WaitAliasReady(context.Background(), 50*time.Millisecond, 10*time.Millisecond)
	require.Error(t, err)

	put, err := http.NewRequest(http.MethodPut, esURL+"/"+physical, nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(put)
	require.NoError(t, err)
	_, _ = io.Copy(io.Discard, resp.Body)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)

	body := `{"actions":[{"add":{"index":"` + physical + `","alias":"` + alias + `"}}]}`
	aliasReq, err := http.NewRequest(http.MethodPost, esURL+"/_aliases", strings.NewReader(body))
	require.NoError(t, err)
	aliasReq.Header.Set("Content-Type", "application/json")
	aliasResp, err := http.DefaultClient.Do(aliasReq)
	require.NoError(t, err)
	_, _ = io.Copy(io.Discard, aliasResp.Body)
	require.NoError(t, aliasResp.Body.Close())
	require.Equal(t, http.StatusOK, aliasResp.StatusCode)

	require.NoError(t, client.WaitAliasReady(context.Background(), 10*time.Second, 100*time.Millisecond))
}

func TestKNNBody(t *testing.T) {
	vector := make([]float32, EmbeddingDims)
	vector[0] = 0.25
	raw, err := knnBody(vector, 10, defaultNumCandidates)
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

func TestKNNBodyUsesConfiguredCandidates(t *testing.T) {
	vector := make([]float32, EmbeddingDims)
	raw, err := knnBody(vector, 10, 40)
	require.NoError(t, err)
	var body struct {
		KNN struct {
			NumCandidates int `json:"num_candidates"`
		} `json:"knn"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	assert.Equal(t, 40, body.KNN.NumCandidates)
}
