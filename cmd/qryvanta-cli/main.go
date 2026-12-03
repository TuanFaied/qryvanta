// Command qryvanta-cli is the Qryvanta command-line interface.
//
// It uses the same core as the desktop application. Output is human-readable by default;
// commands that produce data also support --json for scripting.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/TuanFaied/qryvanta/internal/app"
	"github.com/TuanFaied/qryvanta/internal/version"
)

const usage = `Qryvanta command-line interface

Usage:
  qryvanta-cli <command> [flags]
  qryvanta-cli --version

Commands:
  version        Print version information (also --version)
  config path    Print the configuration file path
  config show    Print the effective configuration (JSON)
  connections list [--json]
                 List saved connection profiles (passwords are never shown)
  connections add --name N --server S [--port P] [--database D]
                  [--auth sql|windows] [--user U] [--password-stdin]
                  [--encrypt mandatory|strict|optional] [--trust-server-certificate]
                  [--read-only-intent] [--timeout SECONDS]
                 Save a profile. The password is read from stdin, never from a flag,
                 and stored in the OS credential manager.
  connections test NAME|ID [--json]
                 Connect, report the server version and login, and disconnect
  connections remove NAME|ID
                 Delete a profile and its stored password
  run [--conn NAME|ID] [--database DB] [--file query.sql | --query SQL]
      [--format table|json|csv] [--max-rows N] [--timeout SECONDS] [--allow-writes]
      [--no-history]
                 Run a batch with the desktop app's engine and protections. SQL comes
                 from --query, --file or stdin. Read-only mode follows the settings:
                 it checks each script first and refuses writes to tables, DDL, EXEC
                 and transactions; --allow-writes turns it off for this run. Results
                 go to stdout, messages to stderr. Exit codes: 0 success, 1 query
                 error, 2 usage error, 3 timed out or cancelled (Ctrl+C cancels on
                 the server), 4 refused by read-only mode.
  diagnose [--conn NAME|ID] [--database DB] [--file query.sql | --query SQL]
           [--format text|json] [--plan estimated|actual|none]
           [--probes none|ask|all] [--fail-on SEVERITY] [--timeout SECONDS]
           [--no-history] [--report FILE]
                 Find bugs in a query with the diagnostic engine, as "Execute with
                 debugging" does: static rules, then (with --conn) metadata rules,
                 plan rules and probes. --plan estimated (the default with --conn)
                 compiles the query for its plan without running it; actual runs it
                 under read-only mode and the limits for measured rows, discarding
                 its results; none skips plans. Otherwise nothing but approved probes
                 runs. --probes ask lists each probe's SQL and asks first (the default
                 on a terminal); all runs them within the probe budget; none skips
                 them (the default otherwise). --report writes the session's report
                 to FILE, in the format its extension names (.json, .md or .html),
                 also with --no-history. Exit codes: 0 no findings at or above
                 --fail-on (default high), 1 such findings, 2 usage error, 3 timed
                 out or cancelled, 4 the diagnosis could not run.
  compare --conn NAME|ID --left a.sql --right b.sql [--database DB]
          [--key COL,...] [--columns COL,...] [--map LEFT=RIGHT,...]
          [--case-insensitive] [--format text|json] [--timeout SECONDS]
                 Run two queries (read-only mode and the limits apply) and compare
                 their first result sets exactly. --key matches rows by key and
                 reports added, removed and changed rows (duplicate keys are
                 reported, never resolved); --columns compares only those columns;
                 with neither, whole rows are compared as multisets (duplicates
                 count). Columns match by name, ignoring case; --map pairs columns
                 whose names differ. Numbers compare as numbers (1.0 = 1.00), dates
                 as instants, strings exactly unless --case-insensitive, and NULL
                 equals NULL. A truncated result makes the comparison incomplete.
                 Exit codes: 0 equal, 1 different or incomplete, 2 usage error,
                 4 a query failed or the columns cannot be compared.
  history list [--search TEXT] [--conn NAME] [--outcome OUTCOME] [--kind run|debug]
               [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--limit N] [--format text|json]
  history show ID [--format text|json]
  history delete ID
                 The local history of runs and debugging sessions, shared with the
                 desktop app: run, plan and diagnose record into it (--no-history
                 skips one). list shows the newest first; show prints a session as
                 it was recorded (SQL, runs, findings with their evidence, probes);
                 delete removes one session. Exit codes: 0 success, 1 not found or
                 history unavailable, 2 usage error.
  report ID [--format json|md|html] [--out FILE]
                 A recorded session as a report: json (the versioned report schema,
                 docs/reports/session-report.schema.json), md (for tickets and pull
                 requests) or html (one self-contained, printable file). The format
                 defaults to --out's extension, else json; without --out the report
                 goes to stdout. Reports never hold credentials; result rows appear
                 only when the history kept result samples. Exit codes as for
                 history.
  plan --estimated|--actual [--conn NAME|ID] [--database DB]
       [--file query.sql | --query SQL] [--format xml|json] [--out DIR] [--timeout SECONDS]
       [--no-history]
                 Capture execution plans. --estimated compiles the query without
                 running it (SET SHOWPLAN_XML); --actual runs it under read-only
                 mode and the limits (SET STATISTICS XML) and prints only the plans,
                 never its results. xml (default) writes the showplan XML, which SSMS
                 opens; with several plans use --out DIR to save each as a .sqlplan
                 file. json lists every plan with its batch and statement. Exit codes
                 as for run.
  parse [--file query.sql | --query SQL] [--compat LEVEL] [--json] [--model]
                 Split a script into GO batches and report syntax errors with the
                 T-SQL parser (qryvanta-tsqlparser next to this program, or at
                 QRYVANTA_PARSER_PATH). --model prints the query model as JSON.
                 Exit codes: 0 no errors, 1 syntax errors or parser unavailable,
                 2 usage error.
  data paths [--json]
                 Where your Qryvanta data is: settings, connections and history,
                 logs, the window's WebView2 data, and how many connections have a
                 password in Windows Credential Manager.
  data remove --yes [--json]
                 Delete all of it, including the saved passwords. Close Qryvanta
                 first. It cannot be undone. With --config, only the files of that
                 configuration are deleted (not the logs or the WebView2 data). The Windows
                 uninstaller runs this when you ask it to remove your data.

Global flags:
  --config PATH  Use this configuration file instead of the default
  -h, --help     Show help
`

// errUsage marks errors caused by invalid command-line usage (exit code 2).
var errUsage = errors.New("usage error")

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	// Ctrl+C cancels the context; a running query is then cancelled on the server.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return exitCode(dispatch(ctx, args, stdout, stderr), stdout, stderr)
}

// exitCode prints err as appropriate and returns the process exit code.
func exitCode(err error, stdout, stderr io.Writer) int {
	var ee *exitError
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(stdout, usage)
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprintf(stderr, "qryvanta-cli: %v\n\n%s", err, usage)
		return 2
	case errors.As(err, &ee):
		if !ee.silent {
			fmt.Fprintf(stderr, "qryvanta-cli: %v\n", err)
		}
		return ee.code
	default:
		fmt.Fprintf(stderr, "qryvanta-cli: %v\n", err)
		return 1
	}
}

func dispatch(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("qryvanta-cli", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	configPath := fs.String("config", "", "configuration file path")
	showVersion := fs.Bool("version", false, "print version information")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	rest := fs.Args()
	if *showVersion {
		return cmdVersion(nil, stdout)
	}
	if len(rest) == 0 {
		return flag.ErrHelp
	}

	switch rest[0] {
	case "version":
		return cmdVersion(rest[1:], stdout)
	case "config":
		return cmdConfig(rest[1:], *configPath, stdout)
	case "connections":
		return cmdConnections(rest[1:], app.Options{ConfigPath: *configPath, DisableFileLog: true, DisableHistory: true}, stdout)
	case "run":
		return cmdRun(ctx, rest[1:], app.Options{ConfigPath: *configPath, DisableFileLog: true}, stdout, stderr)
	case "diagnose":
		return cmdDiagnose(ctx, rest[1:], app.Options{ConfigPath: *configPath, DisableFileLog: true}, stdout, stderr)
	case "compare":
		return cmdCompare(ctx, rest[1:], app.Options{ConfigPath: *configPath, DisableFileLog: true, DisableHistory: true}, stdout, stderr)
	case "plan":
		return cmdPlan(ctx, rest[1:], app.Options{ConfigPath: *configPath, DisableFileLog: true}, stdout, stderr)
	case "parse":
		return cmdParse(ctx, rest[1:], app.Options{ConfigPath: *configPath, DisableFileLog: true, DisableHistory: true}, stdout, stderr)
	case "history":
		return cmdHistory(ctx, rest[1:], app.Options{ConfigPath: *configPath, DisableFileLog: true}, stdout)
	case "report":
		return cmdReport(ctx, rest[1:], app.Options{ConfigPath: *configPath, DisableFileLog: true}, stdout, stderr)
	case "data":
		return cmdData(rest[1:], app.Options{ConfigPath: *configPath}, stdout)
	case "help":
		return flag.ErrHelp
	default:
		return fmt.Errorf("%w: unknown command %q", errUsage, rest[0])
	}
}

func cmdVersion(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	v := version.Get()
	if *asJSON {
		return writeJSON(stdout, v)
	}
	_, err := fmt.Fprintf(stdout, "qryvanta %s (commit %s, %s, %s)\n", v.Version, v.Commit, v.GoVersion, v.Platform)
	return err
}

func cmdConfig(args []string, configPath string, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("%w: config needs a subcommand (path, show)", errUsage)
	}
	core, err := app.New(app.Options{ConfigPath: configPath, DisableFileLog: true})
	if err != nil {
		return err
	}
	defer core.Close()

	switch args[0] {
	case "path":
		_, err := fmt.Fprintln(stdout, core.ConfigPath())
		return err
	case "show":
		return writeJSON(stdout, core.Config())
	default:
		return fmt.Errorf("%w: unknown config subcommand %q", errUsage, args[0])
	}
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
