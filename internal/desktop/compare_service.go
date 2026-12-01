package desktop

import (
	"context"
	"time"

	"github.com/TuanFaied/qryvanta/internal/app"
	"github.com/TuanFaied/qryvanta/internal/compare"
	"github.com/TuanFaied/qryvanta/internal/executor"
	"github.com/TuanFaied/qryvanta/internal/session"
)

// CompareService compares two results for the comparison viewer (architecture D6a, D9). The
// results come from the frontend, which keeps run rows in memory only (D9c). The comparison is
// recorded with the left run's session (#82): its options and counts, and its differing rows
// only with result samples on.
type CompareService struct {
	core *app.Core
}

// NewCompareService creates the service.
func NewCompareService(core *app.Core) *CompareService { return &CompareService{core: core} }

// ResultInput is one result set to compare, as the results grid has it.
type ResultInput struct {
	Columns []executor.Column  `json:"columns"`
	Rows    [][]executor.Value `json:"rows"`
	// Truncated is true when a row or size limit stopped the run: the comparison is incomplete.
	Truncated bool `json:"truncated"`
	// RunID is the run the result came from ("" when unknown), and Title its tab's title: the
	// comparison is recorded with the left run's session.
	RunID string `json:"runId"`
	Title string `json:"title"`
}

// CompareOptions choose how to compare (compare.Options).
type CompareOptions struct {
	Keys    []string          `json:"keys"`
	Columns []string          `json:"columns"`
	Mapping map[string]string `json:"mapping"`
	// CaseInsensitive compares strings ignoring case; by default they compare exactly.
	CaseInsensitive bool `json:"caseInsensitive"`
}

// Comparison is the result of Compare. Error is set when the columns cannot be compared
// (missing, or of incompatible types); it names them.
type Comparison struct {
	Error  string         `json:"error"`
	Result compare.Result `json:"result"`
}

// Compare compares two result sets and aligns every row for side-by-side display.
func (s *CompareService) Compare(ctx context.Context, left, right ResultInput, opts CompareOptions) Comparison {
	o := compare.Options{Keys: opts.Keys, Columns: opts.Columns, Mapping: opts.Mapping, Strings: compare.StringsExact, Align: true}
	if opts.CaseInsensitive {
		o.Strings = compare.StringsCaseInsensitive
	}
	res, err := compare.Compare(
		compare.Side{Columns: left.Columns, Rows: left.Rows, Truncated: left.Truncated},
		compare.Side{Columns: right.Columns, Rows: right.Rows, Truncated: right.Truncated}, o)
	if err != nil {
		return Comparison{Error: err.Error()}
	}
	if s.core != nil && left.RunID != "" {
		s.core.RecordComparison(ctx, left.RunID, session.Comparison{
			ComparedAt: time.Now(),
			Left:       session.ComparisonSide{RunID: left.RunID, Title: left.Title, Rows: len(left.Rows), Truncated: left.Truncated},
			Right:      session.ComparisonSide{RunID: right.RunID, Title: right.Title, Rows: len(right.Rows), Truncated: right.Truncated},
			Options:    session.ComparisonOptions{Keys: opts.Keys, Columns: opts.Columns, Mapping: opts.Mapping, Strings: o.Strings},
			Result:     res,
		})
	}
	return Comparison{Result: res}
}

// SuggestKeys proposes key columns when both queries read the same table and one of its keys is
// in both results (from the catalog of the connection). Empty when there is nothing to suggest;
// the user confirms any suggestion.
func (s *CompareService) SuggestKeys(ctx context.Context, connectionID, database, leftSQL, rightSQL string, leftColumns, rightColumns []string) []string {
	keys := s.core.SuggestKeys(ctx, app.AnalysisTarget{ConnectionID: connectionID, Database: database}, leftSQL, rightSQL, leftColumns, rightColumns)
	if keys == nil {
		return []string{}
	}
	return keys
}
