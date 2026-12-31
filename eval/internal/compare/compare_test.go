package compare

import (
	"testing"

	"search_engine/eval/internal/runner"
)

func TestBuildPicksBestAndDelta(t *testing.T) {
	runs := []Run{
		{
			Name:     "base",
			Search:   runner.Endpoint{NDCG: 0.8, Recall: 0.7, P95MS: 10},
			Semantic: runner.Endpoint{NDCG: 0.6, P95MS: 40},
		},
		{
			Name:     "flat-title",
			Search:   runner.Endpoint{NDCG: 0.9, Recall: 0.75, P95MS: 11},
			Semantic: runner.Endpoint{NDCG: 0.5, P95MS: 39},
		},
	}
	got := Build(143, 49, runs)
	if got.Best.SearchNDCG != "flat-title" || got.Best.SemanticNDCG != "base" {
		t.Fatalf("best = %+v", got.Best)
	}
	if got.Runs[0].Delta == nil || got.Runs[1].Delta == nil {
		t.Fatal("expected deltas against base")
	}
	if diff := got.Runs[1].Delta.Search.NDCG - 0.1; diff > 1e-12 || diff < -1e-12 {
		t.Fatalf("delta ndcg = %v", got.Runs[1].Delta.Search.NDCG)
	}
	if got.Runs[0].Delta.Search.NDCG != 0 {
		t.Fatalf("base delta = %v", got.Runs[0].Delta.Search.NDCG)
	}
}

func TestBuildWithoutBaseOmitsDelta(t *testing.T) {
	got := Build(1, 1, []Run{{Name: "only", Search: runner.Endpoint{NDCG: 0.4}}})
	if got.Runs[0].Delta != nil {
		t.Fatal("delta should be omitted without base")
	}
	if got.Best.SearchNDCG != "only" {
		t.Fatalf("best = %+v", got.Best)
	}
}
