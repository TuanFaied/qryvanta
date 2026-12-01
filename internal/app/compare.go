package app

import (
	"context"
	"strings"

	"github.com/TuanFaied/qryvanta/internal/analyzer"
	"github.com/TuanFaied/qryvanta/internal/parser"
)

// SuggestKeys proposes key columns for comparing the results of two queries (architecture D6a):
// a key (primary key, unique constraint or unique index) of a table both queries read, when
// every column of it is in both results. Column names are returned as the left result spells
// them. Nothing is suggested without a connection, when the queries read no common table, or
// when no key of one is in both results; the user always confirms a suggestion.
func (c *Core) SuggestKeys(ctx context.Context, target AnalysisTarget, leftSQL, rightSQL string, leftColumns, rightColumns []string) []string {
	ctx, endOp := c.Begin(ctx)
	defer endOp()
	if target.ConnectionID == "" {
		return nil
	}
	left, err := c.parser.Parse(ctx, leftSQL, parser.Options{Model: true})
	if err != nil {
		return nil
	}
	right, err := c.parser.Parse(ctx, rightSQL, parser.Options{Model: true})
	if err != nil {
		return nil
	}
	rightTables := map[string]bool{}
	for _, n := range analyzer.TableNames(right) {
		rightTables[tableIdentity(n)] = true
	}
	cat, _ := c.catalog(ctx, left, target)
	find := func(cols []string, name string) string {
		for _, c := range cols {
			if strings.EqualFold(c, name) {
				return c
			}
		}
		return ""
	}
	for _, n := range analyzer.TableNames(left) {
		if !rightTables[tableIdentity(n)] {
			continue
		}
		l, ok := cat.Lookup(n)
		if !ok || l.Table == nil {
			continue
		}
	keys:
		for _, key := range l.Table.Keys {
			var out []string
			for _, col := range key {
				name := find(leftColumns, col)
				if name == "" || find(rightColumns, col) == "" {
					continue keys
				}
				out = append(out, name)
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	return nil
}

// tableIdentity compares table names as written, treating an omitted schema as dbo.
func tableIdentity(n parser.ObjectName) string {
	schema := n.Schema
	if schema == "" {
		schema = "dbo"
	}
	return strings.ToLower(n.Database + "." + schema + "." + n.Name)
}
