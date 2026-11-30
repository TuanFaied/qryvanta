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
	"github.com/TuanFaied/qryvanta/internal/session"
	"github.com/TuanFaied/qryvanta/internal/storage"
)

// historyJSONModel is the version of history's JSON documents.
const historyJSONModel = 1

// historyFailure is exit 1: the history cannot be read, or a session is missing.
func historyFailure(err error) error { return &exitError{code: 1, err: err} }

// cmdHistory is "qryvanta-cli history list|show|delete": the history the desktop app and the
// CLI record into.
func cmdHistory(ctx context.Context, args []string, opts app.Options, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("%w: history needs list, show or delete", errUsage)
	}
	sub, args := args[0], args[1:]
	switch sub {
	case "list":
		return historyList(ctx, args, opts, stdout)
	case "show":
		return historyShow(ctx, args, opts, stdout)
	case "delete":
		return historyDelete(ctx, args, opts, stdout)
	default:
		return fmt.Errorf("%w: unknown history command %q (list, show or delete)", errUsage, sub)
	}
}

// openHistory starts the core and returns its history, or why it cannot be read.
func openHistory(ctx context.Context, opts app.Options) (*app.Core, error) {
	core, err := app.New(opts)
	if err != nil {
		return nil, err
	}
	if st := core.HistoryStatus(ctx); !st.Available {
		_ = core.Close()
		reason := st.Reason
		if !st.Enabled {
			reason = "history is turned off in the settings"
		}
		return nil, historyFailure(fmt.Errorf("the history is not available: %s", reason))
	}
	return core, nil
}

// splitID takes the one positional ID, wherever it is among the flags.
func splitID(args []string, valueFlags map[string]bool) (string, []string, error) {
	var id string
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			rest = append(rest, a)
			if name := strings.TrimLeft(a, "-"); valueFlags[name] && !strings.Contains(a, "=") && i+1 < len(args) {
				rest = append(rest, args[i+1])
				i++
			}
			continue
		}
		if id != "" {
			return "", nil, fmt.Errorf("%w: unexpected argument %q", errUsage, a)
		}
		id = a
	}
	if id == "" {
		return "", nil, fmt.Errorf("%w: a session ID is required (see history list)", errUsage)
	}
	return id, rest, nil
}

func parseFormat(fs *flag.FlagSet, args []string) (string, error) {
	format := fs.String("format", "text", "text or json")
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		return "", fmt.Errorf("%w: %v", errUsage, err)
	}
	if fs.NArg() > 0 {
		return "", fmt.Errorf("%w: unexpected argument %q", errUsage, fs.Arg(0))
	}
	if *format != "text" && *format != "json" {
		return "", fmt.Errorf("%w: --format must be text or json", errUsage)
	}
	return *format, nil
}

func historyList(ctx context.Context, args []string, opts app.Options, stdout io.Writer) error {
	fs := flag.NewFlagSet("history list", flag.ContinueOnError)
	var f storage.Filter
	var from, to string
	fs.StringVar(&f.Text, "search", "", "text in the SQL, title or note")
	fs.StringVar(&f.Connection, "conn", "", "connection name (part of it) or ID")
	fs.StringVar(&f.Outcome, "outcome", "", "succeeded, failed, cancelled, timedOut, truncated or refused")
	fs.StringVar(&f.Kind, "kind", "", "run or debug")
	fs.StringVar(&from, "from", "", "first day (YYYY-MM-DD)")
	fs.StringVar(&to, "to", "", "last day (YYYY-MM-DD), included")
	fs.IntVar(&f.Limit, "limit", 50, "at most this many sessions")
	format, err := parseFormat(fs, args)
	if err != nil {
		return err
	}
	if f.Kind != "" && f.Kind != storage.KindRun && f.Kind != storage.KindDebug {
		return fmt.Errorf("%w: --kind must be run or debug", errUsage)
	}
	for _, d := range []struct {
		value string
		into  *time.Time
		end   bool
	}{{from, &f.From, false}, {to, &f.To, true}} {
		if d.value == "" {
			continue
		}
		t, err := time.ParseInLocation("2006-01-02", d.value, time.Local)
		if err != nil {
			return fmt.Errorf("%w: dates are YYYY-MM-DD, got %q", errUsage, d.value)
		}
		if d.end {
			t = t.AddDate(0, 0, 1)
		}
		*d.into = t
	}
	core, err := openHistory(ctx, opts)
	if err != nil {
		return err
	}
	defer core.Close()
	list, err := core.Sessions().List(ctx, f)
	if err != nil {
		return historyFailure(err)
	}
	if format == "json" {
		return writeJSON(stdout, struct {
			Version  int                     `json:"version"`
			Sessions []session.SessionRecord `json:"sessions"`
		}{historyJSONModel, list})
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, "No sessions.")
		return nil
	}
	for _, s := range list {
		outcome := s.Outcome
		if outcome == "" {
			outcome = "not run"
		}
		fmt.Fprintf(stdout, "%s  %s  %-5s  %-10s  %s/%s  %d finding(s)  %s\n", s.ID, s.StartedAt.Local().Format("2006-01-02 15:04"),
			s.Kind, outcome, orDash(s.ConnectionName), orDash(s.Database), s.Findings, preview(s))
	}
	return nil
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// preview is the session's title, or the first line of its SQL.
func preview(s session.SessionRecord) string {
	if s.Title != "" {
		return s.Title
	}
	if !s.HasSQL {
		return "(SQL not stored)"
	}
	// The first line that is not blank or a -- comment.
	line := ""
	for _, l := range strings.Split(s.SQL, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "--") {
			line = l
			break
		}
	}
	if r := []rune(line); len(r) > 80 {
		line = string(r[:79]) + "…"
	}
	return line
}

func historyShow(ctx context.Context, args []string, opts app.Options, stdout io.Writer) error {
	id, rest, err := splitID(args, map[string]bool{"format": true})
	if err != nil {
		return err
	}
	format, err := parseFormat(flag.NewFlagSet("history show", flag.ContinueOnError), rest)
	if err != nil {
		return err
	}
	core, err := openHistory(ctx, opts)
	if err != nil {
		return err
	}
	defer core.Close()
	d, err := core.Sessions().Get(ctx, id)
	if errors.Is(err, session.ErrNotFound) {
		return historyFailure(fmt.Errorf("no session %s in the history", id))
	}
	if err != nil {
		return historyFailure(err)
	}
	if format == "json" {
		return writeJSON(stdout, struct {
			Version int `json:"version"`
			session.Detail
		}{historyJSONModel, d})
	}
	writeSession(stdout, d)
	return nil
}

func writeSession(w io.Writer, d session.Detail) {
	s := d.Session
	kind := "Run"
	if s.Kind == storage.KindDebug {
		kind = "Debugging session"
	}
	fmt.Fprintf(w, "%s %s, %s on %s (%s)\n", kind, s.ID, s.StartedAt.Local().Format("2006-01-02 15:04:05"), orDash(s.ConnectionName), orDash(s.Database))
	if s.Title != "" || s.Note != "" {
		fmt.Fprintf(w, "%s\n%s\n", s.Title, s.Note)
	}
	if s.HasSQL {
		fmt.Fprintf(w, "\n%s\n", strings.TrimRight(s.SQL, "\n"))
	} else {
		fmt.Fprintln(w, "\n(SQL text not stored)")
	}
	for i, r := range d.Runs {
		mode := "read-only"
		if !r.Policy.ReadOnly {
			mode = "writes allowed"
		}
		fmt.Fprintf(w, "\nRun %d: %s, %d row(s), %d ms (%s, timeout %d s, max %d rows)\n", i+1, r.Outcome, r.Rows, r.ElapsedMs, mode,
			r.Policy.TimeoutSeconds, r.Policy.MaxRows)
		if r.Error != "" {
			fmt.Fprintf(w, "  %s\n", r.Error)
		}
		for _, rs := range r.ResultSets {
			fmt.Fprintf(w, "  Result set: %d row(s), columns %s\n", rs.Rows, strings.Join(rs.Columns, ", "))
		}
		for _, m := range r.Messages {
			fmt.Fprintf(w, "  [%s] %s\n", m.Kind, m.Text)
		}
		if len(r.Plans) > 0 {
			fmt.Fprintf(w, "  %d plan(s) recorded\n", len(r.Plans))
		}
	}
	if d.Diagnosis == nil {
		return
	}
	dg := d.Diagnosis
	fmt.Fprintf(w, "\nDiagnosis: %d finding(s)", len(dg.Findings))
	if dg.PlanMode != "" {
		fmt.Fprintf(w, ", %s plan", dg.PlanMode)
	}
	fmt.Fprintln(w)
	for _, f := range dg.Findings {
		fmt.Fprintf(w, "\n%s · %s · %s · line %d, column %d\n  %s\n", strings.ToUpper(string(f.Severity)), classificationLabel[f.Classification],
			f.RuleID, f.Span.Line, f.Span.Column, f.Title)
		for _, e := range f.Evidence {
			fmt.Fprintf(w, "  - %s evidence: %s\n", e.Kind, e.Summary)
		}
	}
	for _, r := range dg.Results {
		if r.Error != "" {
			fmt.Fprintf(w, "\nProbe %s failed: %s\n", r.ProbeID, r.Error)
		} else {
			fmt.Fprintf(w, "\nProbe %s: %s\n", r.ProbeID, r.Summary)
		}
	}
	for _, x := range dg.Dismissed {
		fmt.Fprintf(w, "Dismissed: %s (%s)\n", x.Finding.Title, x.Reason)
	}
}

func historyDelete(ctx context.Context, args []string, opts app.Options, stdout io.Writer) error {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("%w: history delete takes one session ID", errUsage)
	}
	core, err := openHistory(ctx, opts)
	if err != nil {
		return err
	}
	defer core.Close()
	if err := core.Sessions().Delete(ctx, args[0]); err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return historyFailure(fmt.Errorf("no session %s in the history", args[0]))
		}
		return historyFailure(err)
	}
	fmt.Fprintf(stdout, "Deleted session %s.\n", args[0])
	return nil
}
