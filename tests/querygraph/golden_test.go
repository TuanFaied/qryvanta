// Package golden pins the query structure graph (internal/querygraph): for every sample query and
// every parser golden case, the graph built from the parser's expected output
// (tests/parser/samples and tests/parser/cases) is compared with expected/<dir>/<name>.json. The
// parse results are the parser suite's golden files, so this suite needs no sidecar.
//
// After an intended change to the graph, rewrite the expected files and review the diff:
//
//	go test ./tests/querygraph/ -update
package golden

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/TuanFaied/qryvanta/internal/parser"
	"github.com/TuanFaied/qryvanta/internal/querygraph"
)

var update = flag.Bool("update", false, "rewrite the expected .json files from the current output")

type goldenCase struct {
	name, sqlPath, parsePath, wantPath string
}

func cases(t *testing.T) []goldenCase {
	t.Helper()
	var list []goldenCase
	add := func(sqlDir, parseDir, wantDir string) {
		files, err := filepath.Glob(filepath.Join(sqlDir, "*.sql"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			base := strings.TrimSuffix(filepath.Base(f), ".sql")
			list = append(list, goldenCase{name: filepath.Base(wantDir) + "/" + base, sqlPath: f,
				parsePath: filepath.Join(parseDir, base+".json"), wantPath: filepath.Join(wantDir, base+".json")})
		}
	}
	add(filepath.Join("..", "sample_queries"), filepath.Join("..", "parser", "samples"), filepath.Join("expected", "samples"))
	add(filepath.Join("..", "parser", "cases"), filepath.Join("..", "parser", "cases"), filepath.Join("expected", "cases"))
	return list
}

func render(g querygraph.Graph) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(g)
	return buf.Bytes(), err
}

func TestGolden(t *testing.T) {
	all := cases(t)
	samples := 0
	for _, c := range all {
		if strings.HasPrefix(c.name, "samples/") {
			samples++
		}
	}
	if samples != 20 {
		t.Fatalf("sample queries = %d, want the buggy and corrected query of all 10 scenarios", samples)
	}
	for _, gc := range all {
		t.Run(gc.name, func(t *testing.T) {
			sql, err := os.ReadFile(gc.sqlPath)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(gc.parsePath)
			if err != nil {
				t.Fatalf("no parser golden output: %v", err)
			}
			var res parser.Result
			if err := json.Unmarshal(data, &res); err != nil {
				t.Fatal(err)
			}
			g := querygraph.Build(string(sql), &res)
			checkInvariants(t, g, len(utf16.Encode([]rune(string(sql)))))
			got, err := render(g)
			if err != nil {
				t.Fatal(err)
			}
			if *update {
				if err := os.MkdirAll(filepath.Dir(gc.wantPath), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(gc.wantPath, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(gc.wantPath)
			if err != nil {
				t.Fatalf("no expected output (%v); run with -update to create %s, then review it", err, gc.wantPath)
			}
			if !bytes.Equal(bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")), got) {
				t.Errorf("graph differs from %s; run with -update and review the diff", gc.wantPath)
			}
		})
	}
}

// checkInvariants: unique IDs, parents and edge ends exist, parents are subgraphs, spans lie in
// the script, every statement ends in exactly one output, and the order is logical.
func checkInvariants(t *testing.T, g querygraph.Graph, size int) {
	t.Helper()
	if g.Order != querygraph.OrderLogical || g.Version != querygraph.Version {
		t.Fatalf("order %q, version %d", g.Order, g.Version)
	}
	for _, st := range g.Statements {
		nodes := map[string]querygraph.Node{}
		outputs := 0
		for _, n := range st.Nodes {
			if _, dup := nodes[n.ID]; dup {
				t.Fatalf("duplicate node ID %s", n.ID)
			}
			nodes[n.ID] = n
			if n.Kind == querygraph.KindOutput {
				outputs++
			}
			if n.Span.Offset < 0 || n.Span.Length < 0 || n.Span.Offset+n.Span.Length > size {
				t.Fatalf("node %s span %+v outside the script", n.ID, n.Span)
			}
			if n.Label == "" {
				t.Fatalf("node %s has no label", n.ID)
			}
		}
		if outputs != 1 {
			t.Fatalf("statement at %+v has %d outputs", st.Span, outputs)
		}
		for _, n := range st.Nodes {
			if n.Parent != "" && nodes[n.Parent].Kind != querygraph.KindSubgraph {
				t.Fatalf("node %s's parent %s is not a subgraph", n.ID, n.Parent)
			}
		}
		for _, e := range st.Edges {
			if _, ok := nodes[e.From]; !ok {
				t.Fatalf("edge from unknown node %s", e.From)
			}
			if _, ok := nodes[e.To]; !ok {
				t.Fatalf("edge to unknown node %s", e.To)
			}
		}
	}
}
