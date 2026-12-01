package desktop

import (
	"context"
	"strings"
	"testing"

	"github.com/TuanFaied/qryvanta/internal/executor"
)

func TestCompareServiceAlignsRows(t *testing.T) {
	s := &CompareService{}
	cols := []executor.Column{{Name: "ID", Type: "INT"}, {Name: "Name", Type: "NVARCHAR"}}
	// Values arrive from JavaScript: integers as float64.
	left := ResultInput{Columns: cols, Rows: [][]executor.Value{{float64(1), "Ann"}, {float64(2), "Bob"}}}
	right := ResultInput{Columns: cols, Rows: [][]executor.Value{{float64(1), "ann"}, {float64(3), "Cy"}}, Truncated: true}
	c := s.Compare(context.Background(), left, right, CompareOptions{Keys: []string{"ID"}, CaseInsensitive: true})
	if c.Error != "" || c.Result.Mode != "key" || c.Result.Complete || len(c.Result.Aligned) != 3 {
		t.Fatalf("comparison = %+v", c)
	}
	if s := c.Result.Summary; s.Same != 1 || s.Removed != 1 || s.Added != 1 {
		t.Fatalf("summary = %+v", s)
	}
	bad := s.Compare(context.Background(), left, ResultInput{Columns: []executor.Column{{Name: "ID", Type: "NVARCHAR"}}}, CompareOptions{})
	if !strings.Contains(bad.Error, "incompatible types") {
		t.Fatalf("error = %q", bad.Error)
	}
}

func TestSuggestKeysWithoutAConnection(t *testing.T) {
	s := testAnalysisService(t, nil)
	cs := NewCompareService(s.core)
	if keys := cs.SuggestKeys(context.Background(), "", "", "SELECT 1", "SELECT 1", []string{"a"}, []string{"a"}); keys == nil || len(keys) != 0 {
		t.Fatalf("keys = %v", keys)
	}
}
