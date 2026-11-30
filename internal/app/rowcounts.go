package app

import (
	"github.com/TuanFaied/qryvanta/internal/instrumentation"
	"github.com/TuanFaied/qryvanta/internal/querygraph"
	"github.com/TuanFaied/qryvanta/internal/rowcount"
)

// RowCounts returns the row-count overlay of an analysis (architecture D9): the structure graph
// of its SQL with the counts its probe results and plans give each step. Results of a probe run
// in progress are included as they arrive, and a probe that ran again counts with its latest
// result. Steps nothing measured are unavailable.
func (c *Core) RowCounts(analysisID string) (querygraph.Graph, rowcount.Overlay, error) {
	rec := c.analyses.get(analysisID)
	if rec == nil {
		return querygraph.Graph{}, rowcount.Overlay{}, ErrAnalysisNotFound
	}
	c.analyses.mu.Lock()
	latest := map[string]int{}
	var results []instrumentation.Result
	add := func(r instrumentation.Result) {
		if i, ok := latest[r.ProbeID]; ok {
			results[i] = r
			return
		}
		latest[r.ProbeID] = len(results)
		results = append(results, r)
	}
	for _, run := range rec.runs {
		for _, r := range run.Results {
			add(r)
		}
	}
	for _, r := range rec.partial {
		add(r)
	}
	c.analyses.mu.Unlock()

	graph := querygraph.Build(rec.sql, rec.result)
	return graph, rowcount.Build(rowcount.Input{Result: rec.result, Graph: graph, Plans: rec.plans,
		Probes: rec.probes, Results: results, Findings: rec.findings}), nil
}
