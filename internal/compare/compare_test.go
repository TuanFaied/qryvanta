package compare

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/TuanFaied/qryvanta/internal/executor"
)

func cols(spec ...string) []executor.Column {
	out := make([]executor.Column, len(spec))
	for i, s := range spec {
		name, typ, _ := strings.Cut(s, ":")
		out[i] = executor.Column{Name: name, Type: typ, Nullable: true}
	}
	return out
}

func rows(rs ...[]executor.Value) [][]executor.Value { return rs }

func r(vs ...executor.Value) []executor.Value { return vs }

func mustCompare(t *testing.T, l, rr Side, o Options) Result {
	t.Helper()
	res, err := Compare(l, rr, o)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

var people = cols("ID:INT", "Name:NVARCHAR", "Amount:DECIMAL")

func TestKeyMode(t *testing.T) {
	left := Side{Columns: people, Rows: rows(r(int64(1), "Ann", "10.50"), r(int64(2), "Bob", "3"), r(int64(3), "Cy", nil))}
	right := Side{Columns: people, Rows: rows(r(int64(3), "Cy", nil), r(int64(2), "Bob", "4.00"), r(int64(4), "Dee", "1"))}
	res := mustCompare(t, left, right, Options{Keys: []string{"id"}})
	if res.Mode != ModeKey || res.Equal || !res.Complete {
		t.Fatalf("mode %s equal %v complete %v", res.Mode, res.Equal, res.Complete)
	}
	want := Summary{LeftRows: 3, RightRows: 3, Same: 1, Added: 1, Removed: 1, Changed: 1}
	if res.Summary != want {
		t.Fatalf("summary = %+v, want %+v", res.Summary, want)
	}
	// Ordered by key: 1 removed, 2 changed (Amount), 4 added. 3 is the same: NULL = NULL.
	got := []string{}
	for _, d := range res.Rows {
		got = append(got, fmt.Sprintf("%s %v %v", d.Kind, d.Key, d.Changed))
	}
	if !reflect.DeepEqual(got, []string{"removed [1] []", "changed [2] [Amount]", "added [4] []"}) {
		t.Fatalf("rows = %v", got)
	}
	if res.Rows[1].Left[2] != "3" || res.Rows[1].Right[2] != "4.00" {
		t.Fatalf("changed values: %v → %v", res.Rows[1].Left, res.Rows[1].Right)
	}
	if !slices.ContainsFunc(res.Notes, func(n string) bool { return strings.Contains(n, "NULL is treated as equal to NULL") }) {
		t.Fatalf("notes = %v", res.Notes)
	}
}

func TestKeyModeReportsDuplicateKeys(t *testing.T) {
	left := Side{Columns: people, Rows: rows(r(int64(1), "Ann", "1"), r(int64(1), "Ann2", "2"), r(int64(2), "Bob", "3"))}
	right := Side{Columns: people, Rows: rows(r(int64(1), "Ann", "1"), r(int64(2), "Bob", "3"), r(int64(2), "Bob", "3"))}
	res := mustCompare(t, left, right, Options{Keys: []string{"ID"}})
	if res.Equal || len(res.Rows) != 0 || res.Summary.DuplicateKeys != 2 {
		t.Fatalf("result = %+v", res)
	}
	if d := res.DuplicateKeys; d[0].Side != "left" || d[0].Key[0] != int64(1) || d[0].Rows != 2 || d[1].Side != "right" || d[1].Key[0] != int64(2) {
		t.Fatalf("duplicates = %+v", d)
	}
}

func TestMultisetCountsDuplicates(t *testing.T) {
	c := cols("Name:NVARCHAR")
	left := Side{Columns: c, Rows: rows(r("a"), r("a"), r("a"), r("b"))}
	right := Side{Columns: c, Rows: rows(r("a"), r("c"), r("b"))}
	res := mustCompare(t, left, right, Options{})
	if res.Mode != ModeMultiset || res.Equal {
		t.Fatalf("%+v", res)
	}
	want := Summary{LeftRows: 4, RightRows: 3, Same: 2, Added: 1, Removed: 2}
	if res.Summary != want {
		t.Fatalf("summary = %+v", res.Summary)
	}
	if d := res.Rows[0]; d.Kind != RowRemoved || d.Left[0] != "a" || d.LeftCount != 3 || d.RightCount != 1 {
		t.Fatalf("row 0 = %+v", d)
	}
	if d := res.Rows[1]; d.Kind != RowAdded || d.Right[0] != "c" || d.LeftCount != 0 || d.RightCount != 1 || d.Left != nil {
		t.Fatalf("row 1 = %+v", d)
	}
}

func TestSelectedColumnsIgnoreTheRest(t *testing.T) {
	left := Side{Columns: people, Rows: rows(r(int64(1), "Ann", "1"), r(int64(2), "Bob", "2"))}
	right := Side{Columns: people, Rows: rows(r(int64(9), "Ann", "1"), r(int64(8), "Bob", "2.0"))}
	res := mustCompare(t, left, right, Options{Columns: []string{"Name", "Amount"}})
	if res.Mode != ModeColumns || !res.Equal || len(res.Columns) != 2 {
		t.Fatalf("%+v", res)
	}
}

func TestValuesCompareBySQLSemantics(t *testing.T) {
	cases := []struct {
		name        string
		lt, rt      string
		lv, rv      executor.Value
		equal       bool
		insensitive bool
	}{
		{"decimal scale", "DECIMAL", "DECIMAL", "1.0", "1.00", true, false},
		{"decimal vs int", "INT", "NUMERIC", int64(5), "5.000", true, false},
		{"big integer as text", "BIGINT", "BIGINT", "9007199254740993", "9007199254740993", true, false},
		{"decimal differs", "DECIMAL", "DECIMAL", "1.01", "1.0", false, false},
		{"money", "MONEY", "DECIMAL", "12.3400", "12.34", true, false},
		{"float", "FLOAT", "REAL", 0.5, 0.5, true, false},
		{"float vs decimal as float", "FLOAT", "DECIMAL", 0.25, "0.250", true, false},
		{"negative zero", "FLOAT", "FLOAT", 0.0, math.Copysign(0, -1), true, false},
		{"datetime precision", "DATETIME2", "DATETIME", "2026-01-31T10:00:00.5", "2026-01-31T10:00:00.5000000", true, false},
		{"date vs datetime midnight", "DATE", "DATETIME2", "2026-01-31", "2026-01-31T00:00:00", true, false},
		{"datetime differs", "DATETIME2", "DATETIME2", "2026-01-31T10:00:00", "2026-01-31T10:00:00.0000001", false, false},
		{"offset same instant", "DATETIMEOFFSET", "DATETIMEOFFSET", "2026-01-31T10:00:00+02:00", "2026-01-31T08:00:00Z", true, false},
		{"time", "TIME", "TIME", "10:00:00.1", "10:00:00.1000000", true, false},
		{"string exact", "NVARCHAR", "VARCHAR", "Ann", "ann", false, false},
		{"string case-insensitive", "NVARCHAR", "VARCHAR", "Ann", "ann", true, true},
		{"trailing spaces count", "NVARCHAR", "NVARCHAR", "a", "a ", false, true},
		{"accents count", "NVARCHAR", "NVARCHAR", "café", "cafe", false, true},
		{"bit", "BIT", "BIT", true, int64(1), true, false},
		{"binary by bytes", "VARBINARY", "BINARY", "0x0aff", "0x0AFF", true, false},
		{"binary differs", "VARBINARY", "VARBINARY", "0x00", "0x0000", false, false},
		{"guid case", "UNIQUEIDENTIFIER", "UNIQUEIDENTIFIER", "6f9619ff-8b86-d011-b42d-00c04fc964ff", "6F9619FF-8B86-D011-B42D-00C04FC964FF", true, false},
		{"null vs null", "INT", "INT", nil, nil, true, false},
		{"null vs zero", "INT", "INT", nil, int64(0), false, false},
		{"null vs empty string", "NVARCHAR", "NVARCHAR", nil, "", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := Options{}
			if c.insensitive {
				o.Strings = StringsCaseInsensitive
			}
			res := mustCompare(t, Side{Columns: cols("V:" + c.lt), Rows: rows(r(c.lv))}, Side{Columns: cols("V:" + c.rt), Rows: rows(r(c.rv))}, o)
			if res.Equal != c.equal {
				t.Fatalf("%v (%s) vs %v (%s): equal = %v, want %v", c.lv, c.lt, c.rv, c.rt, res.Equal, c.equal)
			}
		})
	}
}

func TestIncompatibleAndMissingColumnsAreErrors(t *testing.T) {
	for _, c := range []struct {
		l, r []executor.Column
		o    Options
		want string
	}{
		{cols("V:INT"), cols("V:NVARCHAR"), Options{}, "columns V (INT) and V (NVARCHAR) have incompatible types"},
		{cols("V:DATE"), cols("V:DATETIMEOFFSET"), Options{}, "incompatible types"},
		{cols("V:INT"), cols("V:INT"), Options{Keys: []string{"ID"}}, `column "ID" is not in the left result`},
		{cols("ID:INT", "V:INT"), cols("V:INT"), Options{Keys: []string{"ID"}}, `column "ID" is not in the right result`},
		{cols("A:INT"), cols("B:INT"), Options{}, "no column in common"},
	} {
		_, err := Compare(Side{Columns: c.l}, Side{Columns: c.r}, c.o)
		var ce *ColumnError
		if !errors.As(err, &ce) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v vs %v: err = %v, want %q", c.l, c.r, err, c.want)
		}
	}
	if _, err := Compare(Side{Columns: cols("V:INT")}, Side{Columns: cols("V:INT")}, Options{Strings: "accent"}); err == nil {
		t.Error("an unknown string comparison must be refused")
	}
	if _, err := Compare(Side{Columns: cols("V:INT"), Rows: rows(r("x"))}, Side{Columns: cols("V:INT")}, Options{}); err == nil ||
		!strings.Contains(err.Error(), `left result: row 1, column V: "x" is not a number`) {
		t.Errorf("bad value: %v", err)
	}
}

func TestColumnMatching(t *testing.T) {
	left := Side{Columns: cols("ID:INT", "Name:NVARCHAR", "Extra:INT"), Rows: rows(r(int64(1), "Ann", int64(5)))}
	right := Side{Columns: cols("id:INT", "FullName:NVARCHAR", "Other:INT"), Rows: rows(r(int64(1), "Ann", int64(6)))}
	res := mustCompare(t, left, right, Options{Mapping: map[string]string{"name": "FullName"}})
	if len(res.Columns) != 2 || res.Columns[1].Right != "FullName" || res.Equal {
		t.Fatalf("columns %+v equal %v", res.Columns, res.Equal)
	}
	if !reflect.DeepEqual(res.OnlyLeft, []string{"Extra"}) || !reflect.DeepEqual(res.OnlyRight, []string{"Other"}) {
		t.Fatalf("only left %v, only right %v", res.OnlyLeft, res.OnlyRight)
	}
	// The rows match on the compared columns; the result is still not equal: columns differ.
	if len(res.Rows) != 0 || res.Summary.Same != 1 {
		t.Fatalf("rows = %+v", res.Rows)
	}
}

func TestTruncatedInputIsIncomplete(t *testing.T) {
	c := cols("V:INT")
	res := mustCompare(t, Side{Columns: c, Rows: rows(r(int64(1))), Truncated: true}, Side{Columns: c, Rows: rows(r(int64(1)))}, Options{})
	if res.Complete || res.Equal || len(res.Incomplete) != 1 || !strings.Contains(res.Incomplete[0], "left result was truncated") {
		t.Fatalf("%+v", res)
	}
	b := cols("B:VARBINARY")
	long := "0x" + strings.Repeat("AB", 512) + "… (600 bytes)"
	res = mustCompare(t, Side{Columns: b, Rows: rows(r(long))}, Side{Columns: b, Rows: rows(r(long))}, Options{})
	if res.Complete || res.Equal || !strings.Contains(strings.Join(res.Incomplete, " "), "first bytes and length") {
		t.Fatalf("%+v", res)
	}
}

func TestEmptyResults(t *testing.T) {
	c := cols("V:INT")
	if res := mustCompare(t, Side{Columns: c}, Side{Columns: c}, Options{}); !res.Equal || res.Rows == nil {
		t.Fatalf("%+v", res)
	}
	res := mustCompare(t, Side{Columns: c}, Side{Columns: c, Rows: rows(r(int64(1)))}, Options{Keys: []string{"V"}})
	if res.Equal || res.Summary.Added != 1 {
		t.Fatalf("%+v", res)
	}
}

// Property tests over random results with few distinct values, so duplicates, NULLs and
// overlapping keys are common.

func randomSide(rng *rand.Rand) Side {
	c := cols("K:INT", "S:NVARCHAR", "D:DECIMAL", "F:FLOAT", "T:DATETIME2")
	n := rng.IntN(12)
	var rs [][]executor.Value
	for range n {
		row := r(int64(rng.IntN(6)), []string{"a", "A", "b", ""}[rng.IntN(4)], []string{"1", "1.0", "2.50", "-3"}[rng.IntN(4)],
			[]float64{0.5, 1, 2.25}[rng.IntN(3)], []string{"2026-01-01", "2026-01-01T10:00:00.5"}[rng.IntN(2)])
		for i := range row {
			if rng.IntN(8) == 0 {
				row[i] = nil
			}
		}
		rs = append(rs, row)
	}
	return Side{Columns: c, Rows: rs}
}

func optionsFor(rng *rand.Rand) Options {
	switch rng.IntN(4) {
	case 0:
		return Options{Keys: []string{"K"}}
	case 1:
		return Options{Columns: []string{"S", "D"}, Strings: StringsCaseInsensitive}
	case 2:
		return Options{Keys: []string{"K", "S"}, Columns: []string{"F"}}
	}
	return Options{}
}

func TestPropertySelfIsEqual(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range 500 {
		s, o := randomSide(rng), optionsFor(rng)
		res := mustCompare(t, s, s, o)
		if res.Mode == ModeKey {
			// Duplicate keys are reported, even against itself; everything else is equal.
			if len(res.Rows) != 0 || res.Summary.Same+duplicateRows(res) != len(s.Rows) {
				t.Fatalf("case %d: %+v", i, res)
			}
			continue
		}
		if !res.Equal || len(res.Rows) != 0 || res.Summary.Same != len(s.Rows) {
			t.Fatalf("case %d (%+v): %+v", i, o, res)
		}
	}
}

func duplicateRows(res Result) int {
	n := 0
	for _, d := range res.DuplicateKeys {
		if d.Side == "left" {
			n += d.Rows
		}
	}
	return n
}

func invert(kind string) string {
	switch kind {
	case RowAdded:
		return RowRemoved
	case RowRemoved:
		return RowAdded
	}
	return kind
}

func TestPropertySwappingSidesInvertsTheDiff(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for i := range 500 {
		a, b, o := randomSide(rng), randomSide(rng), optionsFor(rng)
		ab, ba := mustCompare(t, a, b, o), mustCompare(t, b, a, o)
		if ab.Equal != ba.Equal || len(ab.Rows) != len(ba.Rows) || ab.Summary.Added != ba.Summary.Removed ||
			ab.Summary.Removed != ba.Summary.Added || ab.Summary.Changed != ba.Summary.Changed || ab.Summary.Same != ba.Summary.Same {
			t.Fatalf("case %d: %+v vs %+v", i, ab.Summary, ba.Summary)
		}
		for j := range ab.Rows {
			x, y := ab.Rows[j], ba.Rows[j]
			if invert(x.Kind) != y.Kind || x.LeftCount != y.RightCount || x.RightCount != y.LeftCount ||
				!reflect.DeepEqual(x.Changed, y.Changed) {
				t.Fatalf("case %d row %d: %+v vs %+v", i, j, x, y)
			}
		}
		if len(ab.DuplicateKeys) != len(ba.DuplicateKeys) {
			t.Fatalf("case %d: duplicates %v vs %v", i, ab.DuplicateKeys, ba.DuplicateKeys)
		}
	}
}

func TestPropertyRowOrderNeverMatters(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	for i := range 500 {
		a, b, o := randomSide(rng), randomSide(rng), optionsFor(rng)
		want := mustCompare(t, a, b, o)
		shuffled := func(s Side) Side {
			rs := slices.Clone(s.Rows)
			rng.Shuffle(len(rs), func(i, j int) { rs[i], rs[j] = rs[j], rs[i] })
			return Side{Columns: s.Columns, Rows: rs}
		}
		got := mustCompare(t, shuffled(a), shuffled(b), o)
		if want.Mode != ModeKey {
			// Multiset modes: the whole diff is the same, values included (equal rows of a
			// group may display differently, so compare kinds and counts).
			if got.Summary != want.Summary || len(got.Rows) != len(want.Rows) {
				t.Fatalf("case %d: %+v vs %+v", i, got.Summary, want.Summary)
			}
			for j := range got.Rows {
				g, w := got.Rows[j], want.Rows[j]
				if g.Kind != w.Kind || g.LeftCount != w.LeftCount || g.RightCount != w.RightCount {
					t.Fatalf("case %d row %d: %+v vs %+v", i, j, g, w)
				}
			}
			continue
		}
		if got.Summary != want.Summary || len(got.Rows) != len(want.Rows) {
			t.Fatalf("case %d (key): %+v vs %+v", i, got.Summary, want.Summary)
		}
	}
}

func alignedOf(res Result) []string {
	var out []string
	for _, a := range res.Aligned {
		s := fmt.Sprintf("%s %d/%d", a.Kind, a.Left, a.Right)
		if len(a.Changed) > 0 {
			s += fmt.Sprintf(" %v", a.Changed)
		}
		if a.LeftCount+a.RightCount > 0 {
			s += fmt.Sprintf(" %d×%d", a.LeftCount, a.RightCount)
		}
		out = append(out, s)
	}
	return out
}

func TestAlignKeyMode(t *testing.T) {
	left := Side{Columns: people, Rows: rows(r(int64(1), "Ann", "10.50"), r(int64(2), "Bob", "3"), r(int64(3), "Cy", nil), r(int64(5), "E", "1"), r(int64(5), "E2", "1"))}
	right := Side{Columns: people, Rows: rows(r(int64(3), "Cy", nil), r(int64(2), "Bob", "4.00"), r(int64(4), "Dee", "1"), r(int64(5), "E", "1"))}
	if res := mustCompare(t, left, right, Options{Keys: []string{"ID"}}); res.Aligned != nil {
		t.Fatal("Aligned without Options.Align")
	}
	res := mustCompare(t, left, right, Options{Keys: []string{"ID"}, Align: true})
	want := []string{"removed 0/-1", "changed 1/1 [2]", "same 2/0", "added -1/2", "duplicate 3/-1", "duplicate 4/-1", "duplicate -1/3"}
	if got := alignedOf(res); !reflect.DeepEqual(got, want) {
		t.Fatalf("aligned = %v\nwant      %v", got, want)
	}
}

func TestAlignMultisetPairsDuplicates(t *testing.T) {
	c := cols("Name:NVARCHAR")
	left := Side{Columns: c, Rows: rows(r("b"), r("a"), r("a"), r("a"))}
	right := Side{Columns: c, Rows: rows(r("c"), r("a"), r("b"))}
	res := mustCompare(t, left, right, Options{Align: true})
	want := []string{"same 1/1 3×1", "removed 2/-1 3×1", "removed 3/-1 3×1", "same 0/2", "added -1/0 0×1"}
	if got := alignedOf(res); !reflect.DeepEqual(got, want) {
		t.Fatalf("aligned = %v\nwant      %v", got, want)
	}
}

func TestPropertyAlignmentCoversEveryRowOnce(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	for i := range 500 {
		a, b, o := randomSide(rng), randomSide(rng), optionsFor(rng)
		o.Align = true
		res := mustCompare(t, a, b, o)
		seenL, seenR := map[int]int{}, map[int]int{}
		kinds := map[string]int{}
		for _, x := range res.Aligned {
			if x.Left >= 0 {
				seenL[x.Left]++
			}
			if x.Right >= 0 {
				seenR[x.Right]++
			}
			kinds[x.Kind]++
		}
		for j := range a.Rows {
			if seenL[j] != 1 {
				t.Fatalf("case %d: left row %d appears %d times", i, j, seenL[j])
			}
		}
		for j := range b.Rows {
			if seenR[j] != 1 {
				t.Fatalf("case %d: right row %d appears %d times", i, j, seenR[j])
			}
		}
		s := res.Summary
		if kinds[RowSame] != s.Same || kinds[RowAdded] != s.Added || kinds[RowRemoved] != s.Removed || kinds[RowChanged] != s.Changed {
			t.Fatalf("case %d: aligned kinds %v, summary %+v", i, kinds, s)
		}
	}
}
