package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var today = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

func allowlist(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "allowlist.txt")
	text := "# ID  EXPIRES  REASON\n\n" + strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func check(t *testing.T, allow, format, report string) (int, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run([]string{"-allowlist", allow, "-format", format, filepath.Join("testdata", report)}, &out, &errOut, today)
	return code, out.String() + errOut.String()
}

func TestGovulncheckFailsOnlyOnCalledVulnerabilities(t *testing.T) {
	code, out := check(t, allowlist(t), "govulncheck", "govulncheck.json")
	if code != 1 || !strings.Contains(out, "FAIL: GO-2026-0001 stdlib@v1.26.0: Panic in the XML decoder (fixed in v1.26.99)") {
		t.Fatalf("exit %d, output:\n%s", code, out)
	}
	if !strings.Contains(out, "info (not called): GO-2026-0002") || strings.Contains(out, "FAIL: GO-2026-0002") {
		t.Fatalf("a vulnerability the code does not call must only inform:\n%s", out)
	}
}

func TestAllowlistAcceptsByIDOrAlias(t *testing.T) {
	for _, id := range []string{"GO-2026-0001", "CVE-2026-1111", "ghsa-aaaa-bbbb-cccc"} {
		code, out := check(t, allowlist(t, id+" 2027-01-31 the plan parser bounds its input"), "govulncheck", "govulncheck.json")
		if code != 0 || !strings.Contains(out, "accepted until 2027-01-31 (the plan parser bounds its input)") {
			t.Fatalf("%s: exit %d, output:\n%s", id, code, out)
		}
	}
}

func TestExpiredAllowlistEntryFails(t *testing.T) {
	code, out := check(t, allowlist(t, "GO-2026-0001 2026-12-01 was accepted"), "govulncheck", "govulncheck.json")
	if code != 1 || !strings.Contains(out, "FAIL (allowlist entry expired 2026-12-01)") {
		t.Fatalf("exit %d, output:\n%s", code, out)
	}
	// An entry expiring today still holds.
	if code, out := check(t, allowlist(t, "GO-2026-0001 2026-12-02 was accepted"), "govulncheck", "govulncheck.json"); code != 0 {
		t.Fatalf("exit %d, output:\n%s", code, out)
	}
}

func TestPnpmFailsOnEveryAdvisory(t *testing.T) {
	code, out := check(t, allowlist(t), "pnpm", "pnpm.json")
	if code != 1 || !strings.Contains(out, "FAIL: GHSA-p98j-92pf-mc4p dompurify@3.4.15 (.>monaco-editor>dompurify): low: DOMPurify") {
		t.Fatalf("exit %d, output:\n%s", code, out)
	}
	if code, out := check(t, allowlist(t, "GHSA-p98j-92pf-mc4p 2027-01-01 Monaco renders no untrusted Markdown"), "pnpm", "pnpm.json"); code != 0 {
		t.Fatalf("allowlisted: exit %d, output:\n%s", code, out)
	}
	if code, out := check(t, allowlist(t), "pnpm", "pnpm-clean.json"); code != 0 || !strings.Contains(out, "no vulnerabilities to fix") {
		t.Fatalf("clean: exit %d, output:\n%s", code, out)
	}
}

func TestStaleExpiredEntryIsReported(t *testing.T) {
	code, out := check(t, allowlist(t, "GHSA-zzzz-zzzz-zzzz 2026-01-01 old"), "pnpm", "pnpm-clean.json")
	if code != 0 || !strings.Contains(out, "allowlist entry GHSA-zzzz-zzzz-zzzz expired on 2026-01-01") {
		t.Fatalf("exit %d, output:\n%s", code, out)
	}
}

func TestBadInput(t *testing.T) {
	for name, lines := range map[string][]string{
		"no reason":   {"GO-2026-0001 2027-01-01"},
		"bad date":    {"GO-2026-0001 01/01/2027 reason"},
		"only the ID": {"GO-2026-0001"},
	} {
		if code, out := check(t, allowlist(t, lines...), "pnpm", "pnpm-clean.json"); code != 2 {
			t.Errorf("%s: exit %d, want 2; output:\n%s", name, code, out)
		}
	}
	if code, _ := check(t, allowlist(t), "npm", "pnpm.json"); code != 2 {
		t.Error("an unknown format must be a usage error")
	}
	if code, _ := check(t, allowlist(t), "pnpm", "missing.json"); code != 2 {
		t.Error("a missing report must be an error")
	}
}

func TestTheRepositoryAllowlistIsValid(t *testing.T) {
	if _, err := readAllowlist(filepath.Join("..", "..", ".github", "audit-allowlist.txt")); err != nil {
		t.Fatal(err)
	}
}
