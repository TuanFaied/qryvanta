package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/TuanFaied/qryvanta/internal/app"
	"github.com/TuanFaied/qryvanta/internal/compare"
	"github.com/TuanFaied/qryvanta/internal/executor"
)

// Exit codes of "compare", documented in the usage text.
const (
	exitDifferent    = 1 // the results differ (or the comparison is incomplete)
	exitNotCompared  = 4 // a query could not run, or the columns cannot be compared
	compareJSONModel = 1 // version of the JSON document
)

type compareOptions struct {
	conn, database, left, right, format, keys, columns, mapping string
	caseInsensitive                                             bool
	timeout                                                     int
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseCompareFlags(args []string) (compareOptions, error) {
	var o compareOptions
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.conn, "conn", "", "connection name or ID")
	fs.StringVar(&o.database, "database", "", "database (default: the connection's)")
	fs.StringVar(&o.left, "left", "", "SQL file of the left query")
	fs.StringVar(&o.right, "right", "", "SQL file of the right query")
	fs.StringVar(&o.keys, "key", "", "key columns, comma-separated (left names)")
	fs.StringVar(&o.columns, "columns", "", "columns to compare, comma-separated (left names)")
	fs.StringVar(&o.mapping, "map", "", "left=right column name pairs, comma-separated")
	fs.BoolVar(&o.caseInsensitive, "case-insensitive", false, "compare strings ignoring case")
	fs.StringVar(&o.format, "format", "text", "text or json")
	fs.IntVar(&o.timeout, "timeout", 0, "query timeout in seconds for each query (0: the settings)")
	if err := fs.Parse(args); err != nil {
		return o, fmt.Errorf("%w: %v", errUsage, err)
	}
	switch {
	case fs.NArg() > 0:
		return o, fmt.Errorf("%w: unexpected argument %q", errUsage, fs.Arg(0))
	case o.conn == "":
		return o, fmt.Errorf("%w: --conn is required", errUsage)
	case o.left == "" || o.right == "":
		return o, fmt.Errorf("%w: --left and --right name the two SQL files", errUsage)
	case o.format != "text" && o.format != "json":
		return o, fmt.Errorf("%w: --format must be text or json", errUsage)
	case o.timeout < 0:
		return o, fmt.Errorf("%w: --timeout must not be negative", errUsage)
	}
	for _, m := range splitList(o.mapping) {
		if l, r, ok := strings.Cut(m, "="); !ok || strings.TrimSpace(l) == "" || strings.TrimSpace(r) == "" {
			return o, fmt.Errorf("%w: --map takes left=right pairs, got %q", errUsage, m)
		}
	}
	return o, nil
}

func (o compareOptions) options() compare.Options {
	opts := compare.Options{Keys: splitList(o.keys), Columns: splitList(o.columns), Strings: compare.StringsExact}
	if o.caseInsensitive {
		opts.Strings = compare.StringsCaseInsensitive
	}
	if pairs := splitList(o.mapping); len(pairs) > 0 {
		opts.Mapping = map[string]string{}
		for _, m := range pairs {
			l, r, _ := strings.Cut(m, "=")
			opts.Mapping[strings.TrimSpace(l)] = strings.TrimSpace(r)
		}
	}
	return opts
}

// compareResult is the JSON output of "compare".
type compareResult struct {
	Version    int            `json:"version"`
	Connection string         `json:"connection"`
	Database   string         `json:"database"`
	Left       sideInfo       `json:"left"`
	Right      sideInfo       `json:"right"`
	Result     compare.Result `json:"result"`
}

type sideInfo struct {
	File string `json:"file"`
	// ResultSets is how many result sets the query returned; the first one is compared.
	ResultSets int  `json:"resultSets"`
	Rows       int  `json:"rows"`
	Truncated  bool `json:"truncated"`
}

// resultSink keeps the first result set of a run.
type resultSink struct {
	sets    int
	columns []executor.Column
	rows    [][]executor.Value
}

func (s *resultSink) ResultSet(index int, columns []executor.Column) error {
	s.sets++
	if index == 0 {
		s.columns = columns
	}
	return nil
}

func (s *resultSink) Rows(index int, rows [][]executor.Value) error {
	if index == 0 {
		s.rows = append(s.rows, rows...)
	}
	return nil
}

func (s *resultSink) Message(executor.Message) error { return nil }

func cmdCompare(ctx context.Context, args []string, opts app.Options, stdout, stderr io.Writer) error {
	o, err := parseCompareFlags(args)
	if err != nil {
		return err
	}
	leftSQL, err := readBatch(runOptions{file: o.left})
	if err != nil {
		return err
	}
	rightSQL, err := readBatch(runOptions{file: o.right})
	if err != nil {
		return err
	}
	core, err := app.New(opts)
	if err != nil {
		return err
	}
	defer core.Close()
	prof, err := resolveProfile(core.Connections(), o.conn)
	if err != nil {
		return err
	}
	server, err := core.Pool().Connect(ctx, prof.ID)
	if err != nil {
		return &exitError{code: exitNotCompared, err: fmt.Errorf("connection %q failed: %w", prof.Name, err)}
	}
	database := o.database
	if database == "" {
		database = server.Database
	}
	limits := core.ExecutionLimits()
	if o.timeout > 0 {
		limits.Timeout = time.Duration(o.timeout) * time.Second
	}

	run := func(name, file, sql string) (compare.Side, sideInfo, error) {
		sink := &resultSink{}
		sum := core.Execute(ctx, prof.ID, executor.Request{SQL: sql, Database: database, Limits: limits}, sink)
		info := sideInfo{File: file, ResultSets: sink.sets, Rows: len(sink.rows), Truncated: sum.Outcome == executor.OutcomeTruncated}
		switch {
		case sum.Outcome != executor.OutcomeSucceeded && sum.Outcome != executor.OutcomeTruncated:
			msg := sum.Error
			if msg == "" {
				msg = string(sum.Outcome)
			}
			return compare.Side{}, info, fmt.Errorf("the %s query (%s) did not complete: %s", name, file, msg)
		case sink.sets == 0:
			return compare.Side{}, info, fmt.Errorf("the %s query (%s) returned no result set", name, file)
		}
		if sink.sets > 1 && o.format == "text" {
			fmt.Fprintf(stderr, "qryvanta-cli: the %s query returned %d result sets; the first is compared.\n", name, sink.sets)
		}
		return compare.Side{Columns: sink.columns, Rows: sink.rows, Truncated: info.Truncated}, info, nil
	}
	left, linfo, err := run("left", o.left, leftSQL)
	if err != nil {
		return &exitError{code: exitNotCompared, err: err}
	}
	right, rinfo, err := run("right", o.right, rightSQL)
	if err != nil {
		return &exitError{code: exitNotCompared, err: err}
	}
	res, err := compare.Compare(left, right, o.options())
	if err != nil {
		var ce *compare.ColumnError
		if errors.As(err, &ce) {
			return &exitError{code: exitNotCompared, err: fmt.Errorf("cannot compare: %w", err)}
		}
		return &exitError{code: exitNotCompared, err: err}
	}

	if o.format == "json" {
		if err := writeJSON(stdout, compareResult{Version: compareJSONModel, Connection: prof.Name, Database: database,
			Left: linfo, Right: rinfo, Result: res}); err != nil {
			return err
		}
	} else {
		writeComparison(stdout, res, o.left, o.right)
	}
	if !res.Equal {
		return &exitError{code: exitDifferent, err: errors.New("the results differ"), silent: true}
	}
	return nil
}

// maxTextRows bounds the rows the text output lists; JSON lists them all.
const maxTextRows = 50

func cell(v executor.Value) string {
	if v == nil {
		return "NULL"
	}
	return fmt.Sprint(v)
}

func cells(vs []executor.Value) string {
	parts := make([]string, len(vs))
	for i, v := range vs {
		parts[i] = cell(v)
	}
	return strings.Join(parts, " | ")
}

func writeComparison(w io.Writer, r compare.Result, leftName, rightName string) {
	s := r.Summary
	verdict := "The results differ."
	switch {
	case r.Equal:
		verdict = "The results are equal."
	case !r.Complete && len(r.Rows) == 0 && len(r.DuplicateKeys) == 0:
		verdict = "No difference found, but the comparison is incomplete."
	}
	fmt.Fprintf(w, "%s\nLeft %s: %d rows. Right %s: %d rows. Mode: %s.\n", verdict, leftName, s.LeftRows, rightName, s.RightRows, r.Mode)
	names := make([]string, len(r.Columns))
	for i, c := range r.Columns {
		names[i] = c.Left
		if !strings.EqualFold(c.Left, c.Right) {
			names[i] += "=" + c.Right
		}
		if c.Key {
			names[i] += " (key)"
		}
	}
	fmt.Fprintf(w, "Compared columns: %s\n", strings.Join(names, ", "))
	if r.Mode == compare.ModeKey {
		fmt.Fprintf(w, "Same %d, changed %d, added %d, removed %d, duplicate keys %d.\n", s.Same, s.Changed, s.Added, s.Removed, s.DuplicateKeys)
	} else {
		fmt.Fprintf(w, "Same %d rows; %d more on the right, %d more on the left.\n", s.Same, s.Added, s.Removed)
	}
	if len(r.OnlyLeft) > 0 {
		fmt.Fprintf(w, "Only in the left result (not compared): %s\n", strings.Join(r.OnlyLeft, ", "))
	}
	if len(r.OnlyRight) > 0 {
		fmt.Fprintf(w, "Only in the right result (not compared): %s\n", strings.Join(r.OnlyRight, ", "))
	}
	for _, msg := range r.Incomplete {
		fmt.Fprintf(w, "Incomplete: %s\n", msg)
	}
	for _, d := range r.DuplicateKeys {
		fmt.Fprintf(w, "Duplicate key on the %s: %s appears on %d rows (not compared).\n", d.Side, cells(d.Key), d.Rows)
	}
	for i, d := range r.Rows {
		if i == maxTextRows {
			fmt.Fprintf(w, "… %d more differences (use --format json for all).\n", len(r.Rows)-maxTextRows)
			break
		}
		switch {
		case d.Kind == compare.RowChanged:
			fmt.Fprintf(w, "~ key %s: %s\n    left:  %s\n    right: %s\n", cells(d.Key), strings.Join(d.Changed, ", "), cells(d.Left), cells(d.Right))
		case r.Mode == compare.ModeKey && d.Kind == compare.RowAdded:
			fmt.Fprintf(w, "+ %s\n", cells(d.Right))
		case r.Mode == compare.ModeKey:
			fmt.Fprintf(w, "- %s\n", cells(d.Left))
		default:
			row := d.Left
			if row == nil {
				row = d.Right
			}
			sign := "+"
			if d.Kind == compare.RowRemoved {
				sign = "-"
			}
			fmt.Fprintf(w, "%s %s   (%d× left, %d× right)\n", sign, cells(row), d.LeftCount, d.RightCount)
		}
	}
	for _, n := range r.Notes {
		fmt.Fprintf(w, "Note: %s\n", n)
	}
}
