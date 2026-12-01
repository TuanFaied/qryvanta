package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/TuanFaied/qryvanta/internal/app"
	"github.com/TuanFaied/qryvanta/internal/fsutil"
	"github.com/TuanFaied/qryvanta/internal/report"
	"github.com/TuanFaied/qryvanta/internal/session"
)

// cmdReport is "qryvanta-cli report ID": a recorded session as a JSON, Markdown or HTML report.
func cmdReport(ctx context.Context, args []string, opts app.Options, stdout, stderr io.Writer) error {
	id, rest, err := splitID(args, map[string]bool{"format": true, "out": true})
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	formatFlag := fs.String("format", "", "json, md or html (default: from --out, else json)")
	out := fs.String("out", "", "write the report to this file instead of stdout")
	if err := fs.Parse(rest); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected argument %q", errUsage, fs.Arg(0))
	}
	format := report.JSON
	switch {
	case *formatFlag != "":
		if format, err = report.ParseFormat(*formatFlag); err != nil {
			return fmt.Errorf("%w: %v", errUsage, err)
		}
	case *out != "":
		if format, err = report.FormatOfPath(*out); err != nil {
			return fmt.Errorf("%w: %v (or pass --format)", errUsage, err)
		}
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
	return writeReport(report.Build(d, report.ThisBuild(), time.Now()), format, *out, stdout, stderr)
}

// writeReport writes a report to stdout, or to a file (atomically).
func writeReport(r report.Report, format report.Format, path string, stdout, stderr io.Writer) error {
	if path == "" {
		return report.Write(stdout, r, format)
	}
	var b bytes.Buffer
	if err := report.Write(&b, r, format); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(path, b.Bytes(), 0o644); err != nil {
		return fmt.Errorf("the report could not be written: %w", err)
	}
	fmt.Fprintf(stderr, "Report written to %s\n", path)
	return nil
}
