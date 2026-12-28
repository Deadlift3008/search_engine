package quality

import (
	"math"
	"testing"
)

func TestEvaluatePerfectRanking(t *testing.T) {
	got := Evaluate([]string{"a", "b", "c"}, []string{"a", "b"}, 3)
	if got.Recall != 1 || got.HitRate != 1 || got.MRR != 1 || math.Abs(got.NDCG-1) > 1e-9 {
		t.Fatalf("perfect ranking: %+v", got)
	}
}

func TestEvaluateMissAndLateHit(t *testing.T) {
	miss := Evaluate([]string{"x", "y"}, []string{"a"}, 2)
	if miss.Recall != 0 || miss.HitRate != 0 || miss.MRR != 0 || miss.NDCG != 0 {
		t.Fatalf("miss: %+v", miss)
	}
	late := Evaluate([]string{"x", "a", "b"}, []string{"a", "b"}, 3)
	if late.Recall != 1 || late.HitRate != 1 || late.MRR != 0.5 {
		t.Fatalf("late hit: %+v", late)
	}
	if late.NDCG <= 0 || late.NDCG >= 1 {
		t.Fatalf("late ndcg = %v", late.NDCG)
	}
}

func TestEvaluateCutoffAndMean(t *testing.T) {
	cut := Evaluate([]string{"a", "b", "c"}, []string{"c"}, 2)
	if cut.HitRate != 0 || cut.Recall != 0 {
		t.Fatalf("cutoff: %+v", cut)
	}
	mean := Mean([]Scores{
		{Recall: 1, HitRate: 1, MRR: 1, NDCG: 1},
		{Recall: 0, HitRate: 0, MRR: 0, NDCG: 0},
	})
	if mean.Recall != 0.5 || mean.HitRate != 0.5 || mean.MRR != 0.5 || mean.NDCG != 0.5 {
		t.Fatalf("mean: %+v", mean)
	}
}
