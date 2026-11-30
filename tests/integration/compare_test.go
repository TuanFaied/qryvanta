//go:build integration

package integration

import (
	"reflect"
	"testing"

	"github.com/TuanFaied/qryvanta/internal/compare"
	"github.com/TuanFaied/qryvanta/internal/executor"
)

// resultOf runs a sample query through the core (read-only mode and the limits apply) and returns
// its first result set.
func resultOf(t *testing.T, file string) compare.Side {
	t.Helper()
	core, target, ctx := analysisCore(t)
	var col executor.Collector
	sum := core.Execute(ctx, target.ConnectionID, executor.Request{SQL: readSample(t, file), Database: target.Database,
		Limits: core.ExecutionLimits()}, &col)
	if sum.Outcome != executor.OutcomeSucceeded || len(col.Columns) == 0 {
		t.Fatalf("%s: %s %s", file, sum.Outcome, sum.Error)
	}
	return compare.Side{Columns: col.Columns[0], Rows: col.Data[0]}
}

// TestScenarioComparisons: each scenario's buggy result against its corrected one gives the
// difference the manifest documents (comparison), in the mode it names.
func TestScenarioComparisons(t *testing.T) {
	m := loadManifest(t)
	for _, sc := range m.Scenarios {
		t.Run(sc.ID+" "+sc.Title, func(t *testing.T) {
			want := sc.Comparison
			if want == nil {
				t.Fatal("the manifest documents no comparison for this scenario")
			}
			res, err := compare.Compare(resultOf(t, sc.Buggy.File), resultOf(t, sc.Correct.File), compare.Options{Keys: want.Key})
			if err != nil {
				t.Fatal(err)
			}
			got := comparisonOf(res)
			t.Logf("%+v", got)
			if res.Equal || !res.Complete {
				t.Fatalf("buggy and corrected results compare equal=%v complete=%v", res.Equal, res.Complete)
			}
			if got.Same != want.Same || got.Added != want.Added || got.Removed != want.Removed || got.Changed != want.Changed ||
				!reflect.DeepEqual(got.ChangedColumns, want.ChangedColumns) {
				t.Fatalf("comparison = %+v, want %+v", got, *want)
			}
		})
	}
}

func comparisonOf(res compare.Result) expectedComparison {
	c := expectedComparison{Same: res.Summary.Same, Added: res.Summary.Added, Removed: res.Summary.Removed, Changed: res.Summary.Changed}
	seen := map[string]bool{}
	for _, d := range res.Rows {
		for _, col := range d.Changed {
			if !seen[col] {
				seen[col] = true
				c.ChangedColumns = append(c.ChangedColumns, col)
			}
		}
	}
	return c
}
