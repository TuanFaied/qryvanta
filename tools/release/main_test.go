package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestParseVersion(t *testing.T) {
	for in, want := range map[string]version{
		"1.2.3":                  {full: "1.2.3", numeric: "1.2.3"},
		"v1.0.0":                 {full: "1.0.0", numeric: "1.0.0"},
		"0.0.0-test.1":           {full: "0.0.0-test.1", numeric: "0.0.0", prerelease: true},
		"v2.10.0-rc.1+build.7":   {full: "2.10.0-rc.1+build.7", numeric: "2.10.0", prerelease: true},
		"1.0.0+sha.abc":          {full: "1.0.0+sha.abc", numeric: "1.0.0"},
		"65535.0.0":              {full: "65535.0.0", numeric: "65535.0.0"},
		"1.0.0-alpha-beta.0.x-y": {full: "1.0.0-alpha-beta.0.x-y", numeric: "1.0.0", prerelease: true},
	} {
		got, err := parseVersion(in)
		if err != nil || got != want {
			t.Errorf("parseVersion(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "1.2", "1.2.3.4", "01.2.3", "1.2.3-", "1.2.3-01", "vv1.2.3", "1.2.3 beta", "65536.0.0", "1.0.0-rc..1"} {
		if _, err := parseVersion(bad); err == nil {
			t.Errorf("parseVersion(%q) accepted", bad)
		}
	}
}

func TestVersionOutput(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"version", "v1.4.0-rc.2"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "version=1.4.0-rc.2\nnumeric=1.4.0\nprerelease=true\n" {
		t.Errorf("output = %q", out.String())
	}
}

const changelog = `# Changelog

## [Unreleased]

### Added

- Something new.

## [1.1.0] - 2027-02-01

### Fixed

- A bug.

## [1.0.0] - 2027-01-15

First release.

[1.1.0]: https://example.com/compare/v1.0.0...v1.1.0
`

func TestReleaseNotes(t *testing.T) {
	notes := func(s string) (string, error) {
		v, err := parseVersion(s)
		if err != nil {
			t.Fatal(err)
		}
		return releaseNotes(changelog, v)
	}
	if got, err := notes("1.1.0"); err != nil || got != "### Fixed\n\n- A bug.\n" {
		t.Errorf("1.1.0: %q, %v", got, err)
	}
	if got, err := notes("1.0.0"); err != nil || got != "First release.\n" {
		t.Errorf("1.0.0 (before the link definitions): %q, %v", got, err)
	}
	if got, err := notes("1.2.0-rc.1"); err != nil || !strings.HasPrefix(got, "> Pre-release 1.2.0-rc.1") || !strings.Contains(got, "- Something new.") {
		t.Errorf("pre-release without a section: %q, %v", got, err)
	}
	if _, err := notes("1.2.0"); err == nil || !strings.Contains(err.Error(), `"## [1.2.0] - YYYY-MM-DD"`) {
		t.Errorf("release without a section: %v", err)
	}
	// "1.1" must not match "1.1.0" and the like: the heading is matched whole.
	if _, ok := section(changelog, "1.1"); ok {
		t.Error("a partial version matched a heading")
	}
}

func TestStamp(t *testing.T) {
	dir := t.TempDir()
	info := filepath.Join(dir, "info.json")
	config := filepath.Join(dir, "config.yml")
	infoText := "{\n\t\"fixed\": {\n\t\t\"file_version\": \"0.1.0\",\n\t\t\"product_version\": \"0.1.0\"\n\t},\n\t\"info\": {\n\t\t\"0409\": {\n\t\t\t\"FileVersion\": \"0.1.0\",\n\t\t\t\"ProductVersion\": \"0.1.0\",\n\t\t\t\"ProductName\": \"Qryvanta\"\n\t\t}\n\t}\n}"
	configText := "version: '3'\n\ninfo:\n  productName: \"Qryvanta\"\n  version: \"0.1.0\"\n"
	if err := os.WriteFile(info, []byte(infoText), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte(configText), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"stamp", "-info", info, "-config", config, "v1.3.0-rc.1"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	gotInfo, _ := os.ReadFile(info)
	wantInfo := strings.NewReplacer(
		`"file_version": "0.1.0"`, `"file_version": "1.3.0"`,
		`"product_version": "0.1.0"`, `"product_version": "1.3.0"`,
		`"FileVersion": "0.1.0"`, `"FileVersion": "1.3.0-rc.1"`,
		`"ProductVersion": "0.1.0"`, `"ProductVersion": "1.3.0-rc.1"`,
	).Replace(infoText)
	if string(gotInfo) != wantInfo {
		t.Errorf("info.json:\n%s\nwant:\n%s", gotInfo, wantInfo)
	}
	gotConfig, _ := os.ReadFile(config)
	if string(gotConfig) != strings.Replace(configText, `version: "0.1.0"`, `version: "1.3.0"`, 1) {
		t.Errorf("config.yml:\n%s", gotConfig)
	}

	// The repository's own files can be stamped.
	for path, stamp := range map[string]func(string, version) (string, error){
		filepath.Join("..", "..", "build", "windows", "info.json"): stampInfo,
		filepath.Join("..", "..", "build", "config.yml"):           stampConfig,
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stamp(string(data), version{full: "9.9.9", numeric: "9.9.9"}); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestTheRepositoryChangelog(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "CHANGELOG.md"))
	if err != nil {
		t.Fatal(err)
	}
	// The Unreleased heading stays, empty right after a release.
	if !regexp.MustCompile(`(?m)^## \[Unreleased\]$`).Match(data) {
		t.Error("CHANGELOG.md needs a ## [Unreleased] heading")
	}
	// Every released section has notes.
	for _, m := range regexp.MustCompile(`(?m)^## \[(\d+\.\d+\.\d+[^\]]*)\] - \d{4}-\d{2}-\d{2}$`).FindAllStringSubmatch(string(data), -1) {
		if _, ok := section(string(data), m[1]); !ok {
			t.Errorf("CHANGELOG.md section %s is empty", m[1])
		}
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{nil, {"version"}, {"version", "1.0.0", "2.0.0"}, {"publish", "1.0.0"}, {"version", "1.0"}, {"version", "1.0.0+build.7"}} {
		if err := run(args, &bytes.Buffer{}); err == nil {
			t.Errorf("run(%q) succeeded", args)
		}
	}
}
