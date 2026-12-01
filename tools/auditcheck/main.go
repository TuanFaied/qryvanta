// Command auditcheck fails CI on known vulnerabilities in Qryvanta's dependencies, except those
// accepted in the allowlist (docs/security/threat-model.md, "Dependencies").
//
// It reads the JSON output of govulncheck or pnpm audit:
//
//	govulncheck -format json ./... > govulncheck.json
//	go run ./tools/auditcheck -allowlist .github/audit-allowlist.txt -format govulncheck govulncheck.json
//	pnpm audit --json > pnpm-audit.json
//	go run ./tools/auditcheck -allowlist .github/audit-allowlist.txt -format pnpm pnpm-audit.json
//
// For govulncheck, only vulnerabilities the code calls fail (govulncheck's own rule); those in
// modules or packages it does not call are listed but pass. For pnpm, every advisory fails,
// whatever its severity.
//
// The allowlist has one entry per line: the advisory ID (GO-…, GHSA-… or CVE-…), the date it
// expires (YYYY-MM-DD) and the reason it is accepted. Blank lines and # comments are ignored.
// An expired entry fails, so every accepted risk is looked at again.
//
// Exit status: 0 nothing to fix, 1 vulnerabilities or expired entries, 2 bad input.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, time.Now()))
}

func run(args []string, stdout, stderr io.Writer, now time.Time) int {
	fs := flag.NewFlagSet("auditcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	allowPath := fs.String("allowlist", "", "accepted advisories (required)")
	format := fs.String("format", "", "govulncheck or pnpm (required)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *allowPath == "" || fs.NArg() != 1 || (*format != "govulncheck" && *format != "pnpm") {
		fmt.Fprintln(stderr, "usage: auditcheck -allowlist FILE -format govulncheck|pnpm REPORT.json")
		return 2
	}

	allow, err := readAllowlist(*allowPath)
	if err != nil {
		fmt.Fprintln(stderr, "auditcheck:", err)
		return 2
	}
	f, err := os.Open(fs.Arg(0))
	if err != nil {
		fmt.Fprintln(stderr, "auditcheck:", err)
		return 2
	}
	defer f.Close()
	var vulns []vuln
	if *format == "govulncheck" {
		vulns, err = parseGovulncheck(f)
	} else {
		vulns, err = parsePnpm(f)
	}
	if err != nil {
		fmt.Fprintf(stderr, "auditcheck: read %s report: %v\n", *format, err)
		return 2
	}
	return report(vulns, allow, *format, stdout, now)
}

// vuln is one advisory found by a scanner.
type vuln struct {
	ID      string
	Aliases []string
	Summary string
	Where   string // module@version, or the dependency path
	Fixed   string
	// Blocking is false for findings that only inform (govulncheck: code not called).
	Blocking bool
}

type entry struct {
	ID      string
	Expires time.Time
	Reason  string
	Line    int
}

func readAllowlist(path string) ([]entry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []entry
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			return nil, fmt.Errorf("%s:%d: want: ID EXPIRES REASON", path, n)
		}
		exp, err := time.Parse(time.DateOnly, fields[1])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: expiry %q is not YYYY-MM-DD", path, n, fields[1])
		}
		out = append(out, entry{ID: fields[0], Expires: exp, Reason: strings.Join(fields[2:], " "), Line: n})
	}
	return out, sc.Err()
}

// parseGovulncheck reads govulncheck's JSON stream: config, progress, osv and finding objects.
func parseGovulncheck(r io.Reader) ([]vuln, error) {
	type frame struct {
		Module   string `json:"module"`
		Version  string `json:"version"`
		Package  string `json:"package"`
		Function string `json:"function"`
	}
	type message struct {
		OSV *struct {
			ID      string   `json:"id"`
			Aliases []string `json:"aliases"`
			Summary string   `json:"summary"`
		} `json:"osv"`
		Finding *struct {
			OSV          string  `json:"osv"`
			FixedVersion string  `json:"fixed_version"`
			Trace        []frame `json:"trace"`
		} `json:"finding"`
	}
	type osvInfo struct {
		aliases []string
		summary string
	}
	osvs := map[string]osvInfo{}
	byID := map[string]*vuln{}
	var order []string
	dec := json.NewDecoder(r)
	for {
		var m message
		if err := dec.Decode(&m); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		if m.OSV != nil {
			osvs[m.OSV.ID] = osvInfo{m.OSV.Aliases, m.OSV.Summary}
		}
		if f := m.Finding; f != nil && f.OSV != "" {
			v, ok := byID[f.OSV]
			if !ok {
				v = &vuln{ID: f.OSV, Fixed: f.FixedVersion}
				if len(f.Trace) > 0 {
					v.Where = f.Trace[0].Module + "@" + f.Trace[0].Version
				}
				byID[f.OSV] = v
				order = append(order, f.OSV)
			}
			// The first frame is the vulnerable symbol; a function there means the code calls it.
			if len(f.Trace) > 0 && f.Trace[0].Function != "" {
				v.Blocking = true
			}
		}
	}
	out := make([]vuln, 0, len(order))
	for _, id := range order {
		v := *byID[id]
		v.Aliases, v.Summary = osvs[id].aliases, osvs[id].summary
		out = append(out, v)
	}
	return out, nil
}

// parsePnpm reads `pnpm audit --json`.
func parsePnpm(r io.Reader) ([]vuln, error) {
	var doc struct {
		Advisories map[string]struct {
			GHSA     string   `json:"github_advisory_id"`
			CVEs     []string `json:"cves"`
			Title    string   `json:"title"`
			Module   string   `json:"module_name"`
			Severity string   `json:"severity"`
			Patched  string   `json:"patched_versions"`
			Findings []struct {
				Version string   `json:"version"`
				Paths   []string `json:"paths"`
			} `json:"findings"`
		} `json:"advisories"`
	}
	if err := json.NewDecoder(r).Decode(&doc); err != nil {
		return nil, err
	}
	var out []vuln
	for _, a := range doc.Advisories {
		where := a.Module
		if len(a.Findings) > 0 {
			where = a.Module + "@" + a.Findings[0].Version
			if len(a.Findings[0].Paths) > 0 {
				where += " (" + a.Findings[0].Paths[0] + ")"
			}
		}
		out = append(out, vuln{ID: a.GHSA, Aliases: a.CVEs, Summary: a.Severity + ": " + a.Title, Where: where, Fixed: a.Patched, Blocking: true})
	}
	slices.SortFunc(out, func(a, b vuln) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

func report(vulns []vuln, allow []entry, format string, w io.Writer, now time.Time) int {
	today := now.UTC().Truncate(24 * time.Hour)
	failed := false
	used := map[int]bool{}
	for _, v := range vulns {
		line := fmt.Sprintf("%s %s: %s", v.ID, v.Where, v.Summary)
		if v.Fixed != "" {
			line += " (fixed in " + v.Fixed + ")"
		}
		switch e, ok := lookup(allow, v); {
		case !v.Blocking:
			fmt.Fprintln(w, "info (not called):", line)
		case ok && e.Expires.Before(today):
			fmt.Fprintf(w, "FAIL (allowlist entry expired %s): %s\n", e.Expires.Format(time.DateOnly), line)
			used[e.Line], failed = true, true
		case ok:
			fmt.Fprintf(w, "accepted until %s (%s): %s\n", e.Expires.Format(time.DateOnly), e.Reason, line)
			used[e.Line] = true
		default:
			fmt.Fprintln(w, "FAIL:", line)
			failed = true
		}
	}
	for _, e := range allow {
		if !used[e.Line] && e.Expires.Before(today) {
			fmt.Fprintf(w, "note: allowlist entry %s expired on %s; remove it if it is no longer needed\n", e.ID, e.Expires.Format(time.DateOnly))
		}
	}
	if failed {
		fmt.Fprintf(w, "%s: known vulnerabilities. Update the dependency, or accept the risk in the allowlist with a reason and an expiry date.\n", format)
		return 1
	}
	fmt.Fprintf(w, "%s: no vulnerabilities to fix.\n", format)
	return 0
}

func lookup(allow []entry, v vuln) (entry, bool) {
	for _, e := range allow {
		if strings.EqualFold(e.ID, v.ID) || slices.ContainsFunc(v.Aliases, func(a string) bool { return strings.EqualFold(a, e.ID) }) {
			return e, true
		}
	}
	return entry{}, false
}
