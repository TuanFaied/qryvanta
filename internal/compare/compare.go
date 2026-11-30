// Package compare compares two result sets exactly: a buggy query's result against a corrected
// one's, or a result before and after a change. It is pure and deterministic: the same inputs
// always give the same diff, whatever the order of their rows, in O(rows) memory (hashing, never
// pairwise comparison).
//
// Three modes:
//
//   - key: rows are matched by key columns and reported as added, removed or changed (with the
//     changed columns). A key that appears on several rows of one side is reported, never
//     resolved by picking a row.
//   - columns: only the chosen columns are compared, as multisets; the other columns are ignored.
//   - multiset: whole rows are compared as multisets, so duplicates count ("3× on the left, 1× on
//     the right").
//
// Values compare by SQL semantics, not by their display text: exact numerics as decimals
// (1.0 = 1.00), approximate numerics as floats, date and time values as instants at their
// precision, strings exactly or case-insensitively (an explicit choice; collations are not
// guessed), binary by bytes, and NULL equal to NULL (said so in the result's notes).
package compare

import (
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/TuanFaied/qryvanta/internal/executor"
)

// Modes.
const (
	ModeKey      = "key"
	ModeColumns  = "columns"
	ModeMultiset = "multiset"
)

// String comparison choices.
const (
	StringsExact           = "exact"
	StringsCaseInsensitive = "caseInsensitive"
)

// Side is one result set to compare.
type Side struct {
	Columns []executor.Column
	Rows    [][]executor.Value
	// Truncated is true when a row or size limit stopped reading the result: the comparison
	// is then incomplete.
	Truncated bool
}

// Options choose how to compare.
type Options struct {
	// Keys are the key columns (left-side names). With keys the mode is key.
	Keys []string
	// Columns are the columns to compare (left-side names). Without keys, only these columns
	// are compared as multisets (mode columns); with keys, only these are checked for changes.
	// Empty compares every column both sides have.
	Columns []string
	// Mapping maps left column names to right ones, for columns whose names differ. Other
	// columns match by name, ignoring case.
	Mapping map[string]string
	// Strings is StringsExact (the default) or StringsCaseInsensitive.
	Strings string
	// Align asks for Result.Aligned: every row of both sides, paired for side-by-side display.
	Align bool
}

// ColumnPair is one compared column.
type ColumnPair struct {
	Left  string `json:"left"`
	Right string `json:"right"`
	// Kind is how its values compare: exact, approximate, datetime, datetimeoffset, time, string,
	// boolean, binary, guid or other.
	Kind string `json:"kind"`
	Key  bool   `json:"key"`
}

// Row change kinds.
const (
	RowAdded   = "added"   // only on the right (or more often on the right, in multiset modes)
	RowRemoved = "removed" // only on the left (or more often on the left)
	RowChanged = "changed" // key mode: same key, different values
)

// RowDiff is one difference.
type RowDiff struct {
	Kind string `json:"kind"`
	// Key is the key's values (key mode).
	Key []executor.Value `json:"key,omitempty"`
	// Left and Right are the compared columns' values (in Result.Columns order); nil on the side
	// the row is missing from.
	Left  []executor.Value `json:"left"`
	Right []executor.Value `json:"right"`
	// Changed names the changed columns (left names), for RowChanged.
	Changed []string `json:"changed,omitempty"`
	// LeftCount and RightCount are how often the row appears on each side (multiset modes).
	LeftCount  int `json:"leftCount,omitempty"`
	RightCount int `json:"rightCount,omitempty"`
}

// DuplicateKey is a key that appears on several rows of one side (key mode). Its rows are not
// compared: no row is picked over another.
type DuplicateKey struct {
	Side string           `json:"side"` // "left" or "right"
	Key  []executor.Value `json:"key"`
	Rows int              `json:"rows"`
}

// Summary counts the result.
type Summary struct {
	LeftRows  int `json:"leftRows"`
	RightRows int `json:"rightRows"`
	// Same is the number of rows (key mode: keys) equal on both sides.
	Same    int `json:"same"`
	Added   int `json:"added"`
	Removed int `json:"removed"`
	Changed int `json:"changed"`
	// DuplicateKeys is the number of duplicated keys (key mode), on either side.
	DuplicateKeys int `json:"duplicateKeys"`
}

// Result is the diff of two result sets, in a stable order.
type Result struct {
	Mode  string `json:"mode"`
	Equal bool   `json:"equal"`
	// Complete is false when a side was truncated, or values could only be compared partly;
	// Incomplete says why. An incomplete comparison that found no difference is not "equal".
	Complete   bool         `json:"complete"`
	Incomplete []string     `json:"incomplete"`
	Columns    []ColumnPair `json:"columns"`
	// OnlyLeft and OnlyRight are columns found on one side only; they are not compared.
	OnlyLeft      []string       `json:"onlyLeft"`
	OnlyRight     []string       `json:"onlyRight"`
	Summary       Summary        `json:"summary"`
	Rows          []RowDiff      `json:"rows"`
	DuplicateKeys []DuplicateKey `json:"duplicateKeys"`
	// Notes state comparison rules that apply to this result (NULL handling, strings).
	Notes []string `json:"notes"`
	// Aligned lists every row of both sides, paired, in the order of Rows (with Options.Align).
	Aligned []AlignedRow `json:"aligned,omitempty"`
}

// Aligned row kinds: the RowDiff kinds, and these.
const (
	RowSame      = "same"      // equal on both sides
	RowDuplicate = "duplicate" // key mode: a row of a duplicated key, not compared
)

// AlignedRow pairs a left row with a right row (indexes into the inputs' rows; -1 when the row
// has no counterpart).
type AlignedRow struct {
	Kind  string `json:"kind"`
	Left  int    `json:"left"`
	Right int    `json:"right"`
	// Changed are the indexes (into Result.Columns) of the changed columns, for RowChanged.
	Changed []int `json:"changed,omitempty"`
	// LeftCount and RightCount are how often the row's values appear on each side, when they
	// differ (multiset modes): "3× left, 1× right".
	LeftCount  int `json:"leftCount,omitempty"`
	RightCount int `json:"rightCount,omitempty"`
}

// ColumnError is returned when columns cannot be compared: missing or incompatible.
type ColumnError struct{ Msg string }

func (e *ColumnError) Error() string { return e.Msg }

// Compare compares left and right. It returns a ColumnError when a key or chosen column is
// missing, or when matched columns have incompatible types.
func Compare(left, right Side, opts Options) (Result, error) {
	if opts.Strings == "" {
		opts.Strings = StringsExact
	}
	if opts.Strings != StringsExact && opts.Strings != StringsCaseInsensitive {
		return Result{}, fmt.Errorf("unknown string comparison %q", opts.Strings)
	}
	pairs, onlyLeft, onlyRight, err := matchColumns(left.Columns, right.Columns, opts)
	if err != nil {
		return Result{}, err
	}
	res := Result{
		Mode: ModeMultiset, Complete: true, Incomplete: []string{}, Columns: []ColumnPair{},
		OnlyLeft: onlyLeft, OnlyRight: onlyRight, Rows: []RowDiff{}, DuplicateKeys: []DuplicateKey{}, Notes: []string{},
		Summary: Summary{LeftRows: len(left.Rows), RightRows: len(right.Rows)},
	}
	switch {
	case len(opts.Keys) > 0:
		res.Mode = ModeKey
	case len(opts.Columns) > 0:
		res.Mode = ModeColumns
	}
	for _, p := range pairs {
		res.Columns = append(res.Columns, p.ColumnPair)
	}
	if left.Truncated {
		res.Incomplete = append(res.Incomplete, "The left result was truncated by a row or size limit: rows beyond it were not compared.")
	}
	if right.Truncated {
		res.Incomplete = append(res.Incomplete, "The right result was truncated by a row or size limit: rows beyond it were not compared.")
	}

	c := &comparer{pairs: pairs, strings: opts.Strings, leftRows: left.Rows, rightRows: right.Rows}
	lrows, err := c.canonRows(left.Rows, func(p pair) int { return p.li })
	if err != nil {
		return Result{}, fmt.Errorf("left result: %w", err)
	}
	rrows, err := c.canonRows(right.Rows, func(p pair) int { return p.ri })
	if err != nil {
		return Result{}, fmt.Errorf("right result: %w", err)
	}
	if c.shortened {
		res.Incomplete = append(res.Incomplete, "Some binary values are longer than the results keep (512 bytes): they were compared by their first bytes and length only.")
	}
	if c.sawNull {
		res.Notes = append(res.Notes, "NULL is treated as equal to NULL for this comparison (in SQL, NULL = NULL is unknown).")
	}
	if c.sawString {
		if opts.Strings == StringsExact {
			res.Notes = append(res.Notes, "Strings compare exactly (case, accents and trailing spaces count); the database's collation is not applied.")
		} else {
			res.Notes = append(res.Notes, "Strings compare ignoring case (accents and trailing spaces count); the database's collation is not applied.")
		}
	}

	if res.Mode == ModeKey {
		c.byKey(lrows, rrows, &res)
	} else {
		c.multiset(lrows, rrows, &res)
	}
	if opts.Align {
		res.Aligned = c.align(lrows, rrows, res.Mode == ModeKey)
	}
	res.Complete = len(res.Incomplete) == 0
	res.Equal = res.Complete && len(res.Rows) == 0 && len(res.DuplicateKeys) == 0 && len(onlyLeft) == 0 && len(onlyRight) == 0
	return res, nil
}

// pair is a ColumnPair with its column indexes.
type pair struct {
	ColumnPair
	li, ri int
}

func indexOf(cols []executor.Column, name string) int {
	for i, c := range cols {
		if strings.EqualFold(c.Name, name) {
			return i
		}
	}
	return -1
}

// matchColumns pairs the compared columns: keys first, then the chosen columns (or every column
// both sides have), in left order.
func matchColumns(left, right []executor.Column, opts Options) ([]pair, []string, []string, error) {
	rightName := func(l string) string {
		for k, v := range opts.Mapping {
			if strings.EqualFold(k, l) {
				return v
			}
		}
		return l
	}
	var errs []string
	pairOf := func(name string, key bool) (pair, bool) {
		li := indexOf(left, name)
		if li < 0 {
			errs = append(errs, fmt.Sprintf("column %q is not in the left result", name))
			return pair{}, false
		}
		rn := rightName(left[li].Name)
		ri := indexOf(right, rn)
		if ri < 0 {
			errs = append(errs, fmt.Sprintf("column %q is not in the right result", rn))
			return pair{}, false
		}
		lk, rk := kindOf(left[li].Type), kindOf(right[ri].Type)
		kind, ok := compatible(lk, rk)
		if !ok {
			errs = append(errs, fmt.Sprintf("columns %s (%s) and %s (%s) have incompatible types", left[li].Name, left[li].Type, right[ri].Name, right[ri].Type))
			return pair{}, false
		}
		return pair{ColumnPair: ColumnPair{Left: left[li].Name, Right: right[ri].Name, Kind: kind, Key: key}, li: li, ri: ri}, true
	}

	var pairs []pair
	used := map[int]bool{}
	usedRight := map[int]bool{}
	add := func(name string, key bool) {
		p, ok := pairOf(name, key)
		if !ok || used[p.li] {
			return
		}
		used[p.li], usedRight[p.ri] = true, true
		pairs = append(pairs, p)
	}
	for _, k := range opts.Keys {
		add(k, true)
	}
	var onlyLeft, onlyRight []string
	if len(opts.Columns) > 0 {
		for _, c := range opts.Columns {
			add(c, false)
		}
	} else {
		for i, c := range left {
			if used[i] {
				continue
			}
			ri := indexOf(right, rightName(c.Name))
			if ri < 0 {
				onlyLeft = append(onlyLeft, c.Name)
				continue
			}
			add(c.Name, false)
		}
		for i, c := range right {
			if !usedRight[i] {
				onlyRight = append(onlyRight, c.Name)
			}
		}
	}
	if len(errs) > 0 {
		return nil, nil, nil, &ColumnError{Msg: strings.Join(errs, "; ")}
	}
	if len(pairs) == 0 {
		return nil, nil, nil, &ColumnError{Msg: "the results have no column in common to compare"}
	}
	if onlyLeft == nil {
		onlyLeft = []string{}
	}
	if onlyRight == nil {
		onlyRight = []string{}
	}
	return pairs, onlyLeft, onlyRight, nil
}

// Column kinds.
const (
	kindExact       = "exact"
	kindApprox      = "approximate"
	kindDatetime    = "datetime"
	kindDatetimeOff = "datetimeoffset"
	kindTime        = "time"
	kindString      = "string"
	kindBool        = "boolean"
	kindBinary      = "binary"
	kindGUID        = "guid"
	kindOther       = "other"
)

func kindOf(dbType string) string {
	switch strings.ToUpper(dbType) {
	case "TINYINT", "SMALLINT", "INT", "BIGINT", "DECIMAL", "NUMERIC", "MONEY", "SMALLMONEY":
		return kindExact
	case "FLOAT", "REAL":
		return kindApprox
	case "DATE", "DATETIME", "DATETIME2", "SMALLDATETIME":
		return kindDatetime
	case "DATETIMEOFFSET":
		return kindDatetimeOff
	case "TIME":
		return kindTime
	case "CHAR", "VARCHAR", "NCHAR", "NVARCHAR", "TEXT", "NTEXT", "XML", "SYSNAME":
		return kindString
	case "BIT":
		return kindBool
	case "BINARY", "VARBINARY", "IMAGE", "TIMESTAMP", "ROWVERSION":
		return kindBinary
	case "UNIQUEIDENTIFIER":
		return kindGUID
	default:
		return kindOther
	}
}

// compatible returns how two column kinds compare, or false when they cannot be compared.
func compatible(l, r string) (string, bool) {
	switch {
	case l == r:
		return l, true
	case (l == kindExact || l == kindApprox) && (r == kindExact || r == kindApprox):
		return kindApprox, true // SQL converts to float when one side is approximate
	}
	return "", false
}

// canon is a value reduced to what its comparison sees.
type canon struct {
	null bool
	kind string
	num  *big.Rat
	f    float64
	t    time.Time
	s    string
	// hash identifies the value: equal hashes, equal values.
	hash string
}

type comparer struct {
	pairs []pair
	// leftRows and rightRows are the original rows, for the values a diff shows.
	leftRows, rightRows [][]executor.Value

	strings   string
	sawNull   bool
	sawString bool
	shortened bool
}

// canonRows reduces every row to its compared columns' canonical values.
func (c *comparer) canonRows(rows [][]executor.Value, col func(pair) int) ([][]canon, error) {
	out := make([][]canon, len(rows))
	for i, row := range rows {
		cr := make([]canon, len(c.pairs))
		for j, p := range c.pairs {
			idx := col(p)
			if idx >= len(row) {
				return nil, fmt.Errorf("row %d has %d values, fewer than its columns", i+1, len(row))
			}
			v, err := c.canonOf(p.Kind, row[idx])
			if err != nil {
				return nil, fmt.Errorf("row %d, column %s: %w", i+1, p.Left, err)
			}
			cr[j] = v
		}
		out[i] = cr
	}
	return out, nil
}

var datetimeLayouts = []string{"2006-01-02T15:04:05.9999999", "2006-01-02T15:04:05", "2006-01-02 15:04:05.9999999", "2006-01-02"}

func (c *comparer) canonOf(kind string, v executor.Value) (canon, error) {
	if v == nil {
		c.sawNull = true
		return canon{null: true, kind: kind, hash: "∅"}, nil
	}
	text := func() string {
		switch x := v.(type) {
		case string:
			return x
		case int64:
			return strconv.FormatInt(x, 10)
		case float64:
			return strconv.FormatFloat(x, 'g', -1, 64)
		case bool:
			if x {
				return "1"
			}
			return "0"
		}
		return fmt.Sprint(v)
	}
	switch kind {
	case kindExact:
		r, ok := new(big.Rat).SetString(text())
		if !ok {
			return canon{}, fmt.Errorf("%q is not a number", text())
		}
		return canon{kind: kind, num: r, hash: "n" + r.RatString()}, nil
	case kindApprox:
		var f float64
		switch x := v.(type) {
		case float64:
			f = x
		case int64:
			f = float64(x)
		default:
			var err error
			if f, err = strconv.ParseFloat(text(), 64); err != nil {
				return canon{}, fmt.Errorf("%q is not a number", text())
			}
		}
		if f == 0 {
			f = 0 // -0 equals 0
		}
		return canon{kind: kind, f: f, hash: "f" + strconv.FormatFloat(f, 'g', -1, 64)}, nil
	case kindDatetime:
		for _, layout := range datetimeLayouts {
			if t, err := time.Parse(layout, text()); err == nil {
				return canon{kind: kind, t: t, hash: "t" + t.Format(time.RFC3339Nano)}, nil
			}
		}
		return canon{}, fmt.Errorf("%q is not a date and time", text())
	case kindDatetimeOff:
		t, err := time.Parse(time.RFC3339Nano, text())
		if err != nil {
			return canon{}, fmt.Errorf("%q is not a date, time and offset", text())
		}
		// Two offsets for the same instant are equal, as in SQL.
		return canon{kind: kind, t: t, hash: "t" + t.UTC().Format(time.RFC3339Nano)}, nil
	case kindTime:
		t, err := time.Parse("15:04:05.9999999", text())
		if err != nil {
			return canon{}, fmt.Errorf("%q is not a time", text())
		}
		return canon{kind: kind, t: t, hash: "t" + t.Format("15:04:05.999999999")}, nil
	case kindBool:
		var b bool
		switch x := v.(type) {
		case bool:
			b = x
		case int64:
			b = x != 0
		default:
			b = text() == "1" || strings.EqualFold(text(), "true")
		}
		if b {
			return canon{kind: kind, s: "1", hash: "b1"}, nil
		}
		return canon{kind: kind, s: "0", hash: "b0"}, nil
	case kindBinary:
		s := strings.ToUpper(text())
		if strings.Contains(s, "…") {
			c.shortened = true
		}
		return canon{kind: kind, s: s, hash: "x" + s}, nil
	case kindGUID:
		s := strings.ToUpper(text())
		return canon{kind: kind, s: s, hash: "g" + s}, nil
	case kindString:
		c.sawString = true
		s := text()
		key := s
		if c.strings == StringsCaseInsensitive {
			key = foldCase(s)
		}
		return canon{kind: kind, s: key, hash: "s" + key}, nil
	default:
		s := text()
		return canon{kind: kind, s: s, hash: "o" + s}, nil
	}
}

// foldCase maps a string to a form equal for strings that differ only in case.
func foldCase(s string) string {
	return strings.Map(func(r rune) rune { return unicode.ToLower(unicode.ToUpper(r)) }, s)
}

// rowHash identifies a row's compared values (a separator that never occurs in hashes).
func rowHash(row []canon) string {
	var b strings.Builder
	for i, v := range row {
		if i > 0 {
			b.WriteByte(0)
		}
		b.WriteString(v.hash)
	}
	return b.String()
}

// cmpCanon orders two values of one column: NULL first, then by value.
func cmpCanon(a, b canon) int {
	switch {
	case a.null && b.null:
		return 0
	case a.null:
		return -1
	case b.null:
		return 1
	}
	switch a.kind {
	case kindExact:
		return a.num.Cmp(b.num)
	case kindApprox:
		switch {
		case a.f < b.f:
			return -1
		case a.f > b.f:
			return 1
		}
		return 0
	case kindDatetime, kindDatetimeOff, kindTime:
		return a.t.Compare(b.t)
	default:
		return strings.Compare(a.s, b.s)
	}
}

func cmpRows(a, b []canon) int {
	for i := range a {
		if c := cmpCanon(a[i], b[i]); c != 0 {
			return c
		}
	}
	return 0
}

// group is the rows of one side with the same hash (multiset) or key (key mode).
type group struct {
	canon []canon
	rows  []int
}

func groupBy(rows [][]canon, cols []int) (map[string]*group, []string) {
	groups := map[string]*group{}
	var order []string
	for i, r := range rows {
		sub := make([]canon, len(cols))
		for j, c := range cols {
			sub[j] = r[c]
		}
		h := rowHash(sub)
		g, ok := groups[h]
		if !ok {
			g = &group{canon: sub}
			groups[h] = g
			order = append(order, h)
		}
		g.rows = append(g.rows, i)
	}
	return groups, order
}

// multiset compares whole rows (of the compared columns) as multisets.
func (c *comparer) multiset(left, right [][]canon, res *Result) {
	all := make([]int, len(c.pairs))
	for i := range all {
		all[i] = i
	}
	lg, _ := groupBy(left, all)
	rg, _ := groupBy(right, all)
	type entry struct {
		canon []canon
		diff  RowDiff
	}
	var diffs []entry
	consider := func(l, r *group) {
		ln, rn := 0, 0
		var g *group
		if l != nil {
			ln, g = len(l.rows), l
		}
		if r != nil {
			rn = len(r.rows)
			if g == nil {
				g = r
			}
		}
		same := min(ln, rn)
		res.Summary.Same += same
		if ln == rn {
			return
		}
		d := RowDiff{LeftCount: ln, RightCount: rn}
		if ln > rn {
			d.Kind = RowRemoved
			res.Summary.Removed += ln - rn
		} else {
			d.Kind = RowAdded
			res.Summary.Added += rn - ln
		}
		// The rows of a group are equal by comparison, though their display may differ (1.0 and
		// 1.00): the first one stands for them.
		if l != nil {
			d.Left = c.valuesOf(l.rows[0], true)
		}
		if r != nil {
			d.Right = c.valuesOf(r.rows[0], false)
		}
		diffs = append(diffs, entry{canon: g.canon, diff: d})
	}
	for h, l := range lg {
		consider(l, rg[h])
	}
	for h, r := range rg {
		if _, ok := lg[h]; !ok {
			consider(nil, r)
		}
	}
	slices.SortFunc(diffs, func(a, b entry) int { return cmpRows(a.canon, b.canon) })
	for _, d := range diffs {
		res.Rows = append(res.Rows, d.diff)
	}
}

// valuesOf is a row's original values in compared-column order.
func (c *comparer) valuesOf(row int, left bool) []executor.Value {
	src := c.rightRows
	if left {
		src = c.leftRows
	}
	out := make([]executor.Value, len(c.pairs))
	for j, p := range c.pairs {
		idx := p.ri
		if left {
			idx = p.li
		}
		out[j] = src[row][idx]
	}
	return out
}

// byKey matches rows by their key columns.
func (c *comparer) byKey(left, right [][]canon, res *Result) {
	var keyCols, valCols []int
	for i, p := range c.pairs {
		if p.Key {
			keyCols = append(keyCols, i)
		} else {
			valCols = append(valCols, i)
		}
	}
	lg, _ := groupBy(left, keyCols)
	rg, _ := groupBy(right, keyCols)
	type entry struct {
		canon []canon
		diff  RowDiff
	}
	var diffs []entry
	type dup struct {
		canon []canon
		d     DuplicateKey
	}
	var dups []dup
	keyValues := func(row int, left bool) []executor.Value {
		v := c.valuesOf(row, left)
		out := make([]executor.Value, len(keyCols))
		for i, k := range keyCols {
			out[i] = v[k]
		}
		return out
	}
	duplicated := func(g *group, side string, isLeft bool) bool {
		if len(g.rows) < 2 {
			return false
		}
		dups = append(dups, dup{canon: g.canon, d: DuplicateKey{Side: side, Key: keyValues(g.rows[0], isLeft), Rows: len(g.rows)}})
		return true
	}
	for h, l := range lg {
		r := rg[h]
		ld := duplicated(l, "left", true)
		rd := r != nil && duplicated(r, "right", false)
		if ld || rd {
			continue // not compared: no row is picked over another
		}
		if r == nil {
			res.Summary.Removed++
			diffs = append(diffs, entry{l.canon, RowDiff{Kind: RowRemoved, Key: keyValues(l.rows[0], true), Left: c.valuesOf(l.rows[0], true)}})
			continue
		}
		lr, rr := left[l.rows[0]], right[r.rows[0]]
		var changed []string
		for _, vc := range valCols {
			if lr[vc].hash != rr[vc].hash {
				changed = append(changed, c.pairs[vc].Left)
			}
		}
		if len(changed) == 0 {
			res.Summary.Same++
			continue
		}
		res.Summary.Changed++
		diffs = append(diffs, entry{l.canon, RowDiff{Kind: RowChanged, Key: keyValues(l.rows[0], true),
			Left: c.valuesOf(l.rows[0], true), Right: c.valuesOf(r.rows[0], false), Changed: changed}})
	}
	for h, r := range rg {
		if _, ok := lg[h]; ok {
			continue
		}
		if duplicated(r, "right", false) {
			continue
		}
		res.Summary.Added++
		diffs = append(diffs, entry{r.canon, RowDiff{Kind: RowAdded, Key: keyValues(r.rows[0], false), Right: c.valuesOf(r.rows[0], false)}})
	}
	slices.SortFunc(diffs, func(a, b entry) int { return cmpRows(a.canon, b.canon) })
	for _, d := range diffs {
		res.Rows = append(res.Rows, d.diff)
	}
	slices.SortFunc(dups, func(a, b dup) int {
		if c := cmpRows(a.canon, b.canon); c != 0 {
			return c
		}
		return strings.Compare(a.d.Side, b.d.Side)
	})
	for _, d := range dups {
		res.DuplicateKeys = append(res.DuplicateKeys, d.d)
	}
	res.Summary.DuplicateKeys = len(dups)
}

// align pairs every row of both sides, ordered by value (key mode: by key). Multiset groups pair
// their rows one to one, and the rows one side has more of are added or removed. In key mode a
// duplicated key's rows are listed unpaired.
func (c *comparer) align(left, right [][]canon, keyMode bool) []AlignedRow {
	var keyCols, valCols []int
	for i, p := range c.pairs {
		if keyMode && p.Key {
			keyCols = append(keyCols, i)
		} else {
			valCols = append(valCols, i)
		}
	}
	by := valCols
	if keyMode {
		by = keyCols
	}
	lg, lorder := groupBy(left, by)
	rg, rorder := groupBy(right, by)
	type entry struct {
		canon []canon
		l, r  *group
	}
	var entries []entry
	for _, h := range lorder {
		entries = append(entries, entry{lg[h].canon, lg[h], rg[h]})
	}
	for _, h := range rorder {
		if _, ok := lg[h]; !ok {
			entries = append(entries, entry{rg[h].canon, nil, rg[h]})
		}
	}
	slices.SortStableFunc(entries, func(a, b entry) int { return cmpRows(a.canon, b.canon) })

	out := make([]AlignedRow, 0, len(left)+len(right))
	rowsOf := func(g *group) []int {
		if g == nil {
			return nil
		}
		return g.rows
	}
	for _, e := range entries {
		lr, rr := rowsOf(e.l), rowsOf(e.r)
		if keyMode {
			switch {
			case len(lr) > 1 || len(rr) > 1:
				for _, i := range lr {
					out = append(out, AlignedRow{Kind: RowDuplicate, Left: i, Right: -1})
				}
				for _, i := range rr {
					out = append(out, AlignedRow{Kind: RowDuplicate, Left: -1, Right: i})
				}
			case len(rr) == 0:
				out = append(out, AlignedRow{Kind: RowRemoved, Left: lr[0], Right: -1})
			case len(lr) == 0:
				out = append(out, AlignedRow{Kind: RowAdded, Left: -1, Right: rr[0]})
			default:
				var changed []int
				for _, vc := range valCols {
					if left[lr[0]][vc].hash != right[rr[0]][vc].hash {
						changed = append(changed, vc)
					}
				}
				kind := RowSame
				if len(changed) > 0 {
					kind = RowChanged
				}
				out = append(out, AlignedRow{Kind: kind, Left: lr[0], Right: rr[0], Changed: changed})
			}
			continue
		}
		lc, rc := 0, 0
		if len(lr) != len(rr) {
			lc, rc = len(lr), len(rr)
		}
		for i := range max(len(lr), len(rr)) {
			a := AlignedRow{Kind: RowSame, Left: -1, Right: -1, LeftCount: lc, RightCount: rc}
			if i < len(lr) {
				a.Left = lr[i]
			}
			if i < len(rr) {
				a.Right = rr[i]
			}
			switch {
			case a.Left < 0:
				a.Kind = RowAdded
			case a.Right < 0:
				a.Kind = RowRemoved
			}
			out = append(out, a)
		}
	}
	return out
}
