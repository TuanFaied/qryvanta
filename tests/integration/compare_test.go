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

// TestSuggestKeys: both queries of scenario 01 read dbo.Employees, whose primary key is in both
// results; scenario 03's results (a count) have no key column.
func TestSuggestKeys(t *testing.T) {
	core, target, ctx := analysisCore(t)
	cols := func(s compare.Side) []string {
		var out []string
		for _, c := range s.Columns {
			out = append(out, c.Name)
		}
		return out
	}
	for _, c := range []struct {
		buggy, correct string
		want           []string
	}{
		{"01_employees_without_department.buggy.sql", "01_employees_without_department.correct.sql", []string{"EmployeeID"}},
		{"05_date_boundary.buggy.sql", "05_date_boundary.correct.sql", []string{"OrderID"}},
		{"03_duplicate_customers.buggy.sql", "03_duplicate_customers.correct.sql", nil},
	} {
		l, r := resultOf(t, c.buggy), resultOf(t, c.correct)
		got := core.SuggestKeys(ctx, target, readSample(t, c.buggy), readSample(t, c.correct), cols(l), cols(r))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: keys = %v, want %v", c.buggy, got, c.want)
		}
	}
}
