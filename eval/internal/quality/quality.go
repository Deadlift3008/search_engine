// Package quality scores a ranked URL list against a set of relevant URLs.
package quality

import "math"

// Scores are ranking metrics for one query. Relevance is binary.
type Scores struct {
	Recall  float64
	HitRate float64
	MRR     float64
	NDCG    float64
}

// Evaluate scores hits against relevant URLs. k is the cutoff; hits beyond k are ignored.
func Evaluate(hits, relevant []string, k int) Scores {
	if k < 1 {
		k = len(hits)
	}
	if k > len(hits) {
		k = len(hits)
	}
	want := make(map[string]struct{}, len(relevant))
	for _, url := range relevant {
		if url == "" {
			continue
		}
		want[url] = struct{}{}
	}
	if len(want) == 0 {
		return Scores{}
	}
	found := 0
	first := 0
	var dcg float64
	seen := make(map[string]struct{}, k)
	for i := 0; i < k; i++ {
		url := hits[i]
		if _, dup := seen[url]; dup {
			continue
		}
		seen[url] = struct{}{}
		if _, ok := want[url]; !ok {
			continue
		}
		found++
		if first == 0 {
			first = i + 1
		}
		dcg += 1 / math.Log2(float64(i+2))
	}
	var mrr float64
	if first > 0 {
		mrr = 1 / float64(first)
	}
	hit := 0.0
	if found > 0 {
		hit = 1
	}
	ideal := len(want)
	if ideal > k {
		ideal = k
	}
	var idcg float64
	for i := 0; i < ideal; i++ {
		idcg += 1 / math.Log2(float64(i+2))
	}
	ndcg := 0.0
	if idcg > 0 {
		ndcg = dcg / idcg
	}
	return Scores{
		Recall:  float64(found) / float64(len(want)),
		HitRate: hit,
		MRR:     mrr,
		NDCG:    ndcg,
	}
}

// Mean averages scores. An empty list returns zeros.
func Mean(rows []Scores) Scores {
	if len(rows) == 0 {
		return Scores{}
	}
	var sum Scores
	for _, row := range rows {
		sum.Recall += row.Recall
		sum.HitRate += row.HitRate
		sum.MRR += row.MRR
		sum.NDCG += row.NDCG
	}
	n := float64(len(rows))
	return Scores{
		Recall:  sum.Recall / n,
		HitRate: sum.HitRate / n,
		MRR:     sum.MRR / n,
		NDCG:    sum.NDCG / n,
	}
}
