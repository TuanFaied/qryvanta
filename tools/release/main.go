// Command release holds the steps of the release workflow (.github/workflows/release.yml) that
// are worth testing: checking the version a tag names, stamping it into the Windows resources
// and the Wails config, and taking the release notes from the CHANGELOG.
//
//	go run ./tools/release version 1.2.0-rc.1          # GITHUB_OUTPUT lines, or an error
//	go run ./tools/release stamp 1.2.0-rc.1            # build/windows/info.json, build/config.yml
//	go run ./tools/release notes 1.2.0-rc.1 > notes.md # the CHANGELOG section for that version
//
// See CONTRIBUTING.md, "Releasing".
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: release version|stamp|notes [flags] VERSION")
	}
	cmd, args := args[0], args[1:]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	info := fs.String("info", "build/windows/info.json", "Windows version resource (stamp)")
	config := fs.String("config", "build/config.yml", "Wails project config (stamp)")
	changelog := fs.String("changelog", "CHANGELOG.md", "the changelog (notes)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("%s needs exactly one VERSION", cmd)
	}
	v, err := parseVersion(fs.Arg(0))
	if err != nil {
		return err
	}
	if strings.Contains(v.full, "+") {
		return fmt.Errorf("%q: release versions take no build metadata (+...); the commit is stamped separately", v.full)
	}
	switch cmd {
	case "version":
		_, err := fmt.Fprintf(stdout, "version=%s\nnumeric=%s\nprerelease=%t\n", v.full, v.numeric, v.prerelease)
		return err
	case "stamp":
		if err := stampFile(*info, v, stampInfo); err != nil {
			return err
		}
		return stampFile(*config, v, stampConfig)
	case "notes":
		data, err := os.ReadFile(*changelog)
		if err != nil {
			return err
		}
		notes, err := releaseNotes(string(data), v)
		if err != nil {
			return err
		}
		_, err = io.WriteString(stdout, notes)
		return err
	default:
		return fmt.Errorf("unknown command %q (version, stamp or notes)", cmd)
	}
}

// version is a SemVer 2.0 version, as the tag names it without its "v".
type version struct {
	full       string // 1.2.0-rc.1
	numeric    string // 1.2.0: Windows file versions take only numbers
	prerelease bool
}

var semver = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)` +
	`(?:-((?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*))?` +
	`(?:\+([0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*))?$`)

// parseVersion accepts "1.2.3", "v1.2.3" (a tag name) and SemVer pre-release and build suffixes.
func parseVersion(s string) (version, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	m := semver.FindStringSubmatch(s)
	if m == nil {
		return version{}, fmt.Errorf("%q is not a version like 1.2.3 or 1.2.3-rc.1 (SemVer)", s)
	}
	for _, part := range m[1:4] {
		if n, err := strconv.Atoi(part); err != nil || n > 65535 {
			return version{}, fmt.Errorf("%q: Windows file versions take numbers up to 65535", s)
		}
	}
	return version{full: s, numeric: m[1] + "." + m[2] + "." + m[3], prerelease: m[4] != ""}, nil
}

func stampFile(path string, v version, stamp func(string, version) (string, error)) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	out, err := stamp(string(data), v)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return os.WriteFile(path, []byte(out), 0o644) //nolint:gosec // G306: a tracked source file, readable like the others
}

// stampInfo sets the versions in build/windows/info.json, which wails3 generate syso turns into
// the executable's version resource: the fixed (numeric) versions, and the full version in the
// strings Explorer shows. Only the values change, so the file's layout is kept.
func stampInfo(s string, v version) (string, error) {
	for key, value := range map[string]string{
		"file_version": v.numeric, "product_version": v.numeric, "FileVersion": v.full, "ProductVersion": v.full,
	} {
		re := regexp.MustCompile(`("` + key + `"\s*:\s*)"[^"]*"`)
		if !re.MatchString(s) {
			return "", fmt.Errorf("no %q to stamp", key)
		}
		s = re.ReplaceAllString(s, `${1}"`+value+`"`)
	}
	return s, nil
}

// stampConfig sets info.version in build/config.yml (the installer's version).
func stampConfig(s string, v version) (string, error) {
	re := regexp.MustCompile(`(?m)^(  version:\s*)"[^"]*"`)
	if !re.MatchString(s) {
		return "", errors.New(`no info "version" to stamp`)
	}
	return re.ReplaceAllString(s, `${1}"`+v.numeric+`"`), nil
}

// releaseNotes returns the CHANGELOG section of v ("## [1.2.0] - 2027-01-15"), without its heading.
// A pre-release without a section of its own gets the Unreleased section, marked as such; a
// release without one is an error, because its notes would be empty.
func releaseNotes(changelog string, v version) (string, error) {
	if body, ok := section(changelog, v.full); ok {
		return body, nil
	}
	if v.prerelease {
		if body, ok := section(changelog, "Unreleased"); ok {
			return fmt.Sprintf("> Pre-release %s, built from the changes not yet released.\n\n%s", v.full, body), nil
		}
	}
	return "", fmt.Errorf("CHANGELOG has no section for %s: add \"## [%s] - YYYY-MM-DD\" before tagging", v.full, v.full)
}

// section returns the body of the "## [name]" section, up to the next "## " heading or the link
// definitions at the end.
func section(changelog, name string) (string, bool) {
	heading := regexp.MustCompile(`^## \[` + regexp.QuoteMeta(name) + `\]`)
	var b strings.Builder
	found := false
	sc := bufio.NewScanner(strings.NewReader(changelog))
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	for sc.Scan() {
		line := sc.Text()
		if !found {
			found = heading.MatchString(line)
			continue
		}
		if strings.HasPrefix(line, "## ") || regexp.MustCompile(`^\[[^\]]+\]: `).MatchString(line) {
			break
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	body := strings.TrimSpace(b.String())
	if !found || body == "" {
		return "", false
	}
	return body + "\n", true
}
