// Package compare builds a sweep report from named eval runs.
package compare

import "search_engine/eval/internal/runner"

// Run is one named configuration result.
type Run struct {
	Name     string          `json:"name"`
	Params   map[string]any  `json:"params"`
	Search   runner.Endpoint `json:"search"`
	Semantic runner.Endpoint `json:"semantic"`
	Delta    *Delta          `json:"delta,omitempty"`
}

// Delta is the difference against the base configuration.
type Delta struct {
	Search   MetricDelta `json:"search"`
	Semantic MetricDelta `json:"semantic"`
}

// MetricDelta is run minus base for the compared metrics.
type MetricDelta struct {
	Recall  float64 `json:"recall"`
	HitRate float64 `json:"hit_rate"`
	MRR     float64 `json:"mrr"`
	NDCG    float64 `json:"ndcg"`
	P95MS   float64 `json:"p95_ms"`
}

// Best names the configs with the highest nDCG.
type Best struct {
	SearchNDCG   string `json:"search_ndcg"`
	SemanticNDCG string `json:"semantic_ndcg"`
}

// Report is the sweep output.
type Report struct {
	Docs    int   `json:"docs"`
	Queries int   `json:"queries"`
	Runs    []Run `json:"runs"`
	Best    Best  `json:"best"`
}

// Build attaches deltas to base when that name is present and picks the best nDCG.
func Build(docs, queries int, runs []Run) Report {
	var base *Run
	for i := range runs {
		if runs[i].Name == "base" {
			base = &runs[i]
			break
		}
	}
	if base != nil {
		for i := range runs {
			delta := Delta{
				Search:   metricDelta(runs[i].Search, base.Search),
				Semantic: metricDelta(runs[i].Semantic, base.Semantic),
			}
			runs[i].Delta = &delta
		}
	}
	return Report{
		Docs:    docs,
		Queries: queries,
		Runs:    runs,
		Best: Best{
			SearchNDCG:   bestName(runs, func(run Run) float64 { return run.Search.NDCG }),
			SemanticNDCG: bestName(runs, func(run Run) float64 { return run.Semantic.NDCG }),
		},
	}
}

func metricDelta(got, base runner.Endpoint) MetricDelta {
	return MetricDelta{
		Recall:  got.Recall - base.Recall,
		HitRate: got.HitRate - base.HitRate,
		MRR:     got.MRR - base.MRR,
		NDCG:    got.NDCG - base.NDCG,
		P95MS:   got.P95MS - base.P95MS,
	}
}

func bestName(runs []Run, score func(Run) float64) string {
	if len(runs) == 0 {
		return ""
	}
	best := runs[0]
	for _, run := range runs[1:] {
		if score(run) > score(best) {
			best = run
		}
	}
	return best.Name
}
