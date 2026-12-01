// Package app is the composition root shared by the desktop app and the CLI.
//
// It owns configuration, logging and connection profiles, and (in later phases) constructs
// the remaining core implementations: SQL Server dialect, parser sidecar, local store.
// Front ends depend on *Core and never build those pieces themselves.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/TuanFaied/qryvanta/internal/config"
	"github.com/TuanFaied/qryvanta/internal/connection"
	"github.com/TuanFaied/qryvanta/internal/dialect/mssql"
	"github.com/TuanFaied/qryvanta/internal/executor"
	"github.com/TuanFaied/qryvanta/internal/logging"
	"github.com/TuanFaied/qryvanta/internal/parser"
	"github.com/TuanFaied/qryvanta/internal/parser/sidecar"
	"github.com/TuanFaied/qryvanta/internal/schema"
	"github.com/TuanFaied/qryvanta/internal/security"
	"github.com/TuanFaied/qryvanta/internal/session"
	"github.com/TuanFaied/qryvanta/internal/storage"
	"github.com/TuanFaied/qryvanta/internal/version"
)

// Options configures New. Empty paths use the OS defaults.
type Options struct {
	ConfigPath string
	LogDir     string
	// DisableFileLog skips the log file (used by short-lived CLI commands and tests).
	DisableFileLog bool
	// LogExtra additionally receives log output (for example os.Stderr).
	LogExtra io.Writer
	// RecoverInvalidConfig moves an unreadable or invalid config file aside and starts with
	// defaults, recording a startup warning. The desktop app sets it so a bad file cannot
	// prevent the app from opening; the CLI leaves it off and reports the error.
	RecoverInvalidConfig bool
	// ConnectionsPath overrides the connections file (default: connections.json next to the
	// config file).
	ConnectionsPath string
	// Credentials overrides the credential store (default: the OS credential manager).
	// Tests pass connection.NewMemoryStore() so they never touch the real keyring.
	Credentials connection.CredentialStore
	// Driver overrides the database driver (default: SQL Server).
	Driver connection.Driver
	// Schema overrides the metadata reader (default: SQL Server catalog views).
	Schema schema.Reader
	// Access overrides the write-access checker (default: SQL Server permissions).
	Access connection.AccessChecker
	// Runner overrides the query executor (default: SQL Server).
	Runner executor.Runner
	// Parser overrides the T-SQL parser (default: the ScriptDom sidecar next to the executable,
	// or at QRYVANTA_PARSER_PATH). It is closed by Core.Close.
	Parser parser.Parser
	// DisableHistory leaves the history database closed (CLI commands and most tests).
	DisableHistory bool
	// AllowWrites turns read-only mode off for this process regardless of the settings. Only
	// the CLI's explicit --allow-writes flag sets it; it is fixed at startup, so no caller of
	// Execute can change the policy.
	AllowWrites bool
}

// Core holds the shared application state.
type Core struct {
	configPath  string
	log         *logging.Logger
	warnings    []string
	connections *connection.Manager
	schema      schema.Reader
	runner      executor.Runner
	pool        *connection.Pool
	parser      parser.Parser
	meta        metadataCache
	analyses    analysisStore
	allowWrites bool
	hist        history
	sessions    *session.Recorder
	access      accessCache

	mu  sync.RWMutex
	cfg config.Config

	life      *lifetime
	closeOnce sync.Once
	closeErr  error
}

// New loads configuration and starts logging.
//
// If the config file is invalid, New returns an error rather than silently replacing the
// user's file with defaults.
func New(opts Options) (*Core, error) {
	path := opts.ConfigPath
	if path == "" {
		p, err := config.DefaultPath()
		if err != nil {
			return nil, err
		}
		path = p
	}
	var warnings []string
	cfg, err := config.Load(path)
	if err != nil {
		if !opts.RecoverInvalidConfig {
			return nil, err
		}
		backup := fmt.Sprintf("%s.invalid-%s", path, time.Now().Format("20060102-150405"))
		if renameErr := os.Rename(path, backup); renameErr != nil {
			return nil, errors.Join(err, fmt.Errorf("move invalid config aside: %w", renameErr))
		}
		cfg = config.Default()
		warnings = append(warnings, fmt.Sprintf(
			"Your configuration file could not be loaded (%v). It was moved to %s and defaults are in use.", err, backup))
	}

	logDir := ""
	if !opts.DisableFileLog {
		logDir = opts.LogDir
		if logDir == "" {
			d, err := logging.DefaultDir()
			if err != nil {
				return nil, err
			}
			logDir = d
		}
	}
	log, err := logging.New(logging.Options{
		Dir:   logDir,
		Level: logging.ParseLevel(cfg.Logging.Level),
		Extra: opts.LogExtra,
	})
	if err != nil {
		return nil, err
	}

	v := version.Get()
	log.Info("qryvanta starting", "version", v.Version, "commit", v.Commit, "platform", v.Platform)
	for _, w := range warnings {
		log.Warn(w)
	}

	connPath := opts.ConnectionsPath
	if connPath == "" {
		connPath = filepath.Join(filepath.Dir(path), connection.FileName)
	}
	creds := opts.Credentials
	if creds == nil {
		creds = connection.NewKeyringStore()
	}
	conns := connection.NewManager(connection.NewStore(connPath), creds, log.Logger)

	driver := opts.Driver
	if driver == nil {
		driver = mssql.New()
	}
	reader := opts.Schema
	if reader == nil {
		reader = mssql.Metadata{}
	}
	runner := opts.Runner
	if runner == nil {
		runner = mssql.Executor{}
	}
	c := &Core{configPath: path, log: log, cfg: cfg, warnings: warnings, connections: conns, schema: reader, runner: runner,
		allowWrites: opts.AllowWrites, life: newLifetime()}
	c.pool = connection.NewPool(conns, driver, c.openOptions, log.Logger)
	access := opts.Access
	if access == nil {
		access = mssql.Access{}
	}
	c.pool.SetAccessChecker(access)

	c.parser = opts.Parser
	if c.parser == nil {
		// The process starts on first use, so short CLI commands that never parse pay nothing.
		c.parser = sidecar.New(sidecar.Options{Log: log.ForComponent("parser", slog.LevelDebug)})
	}

	c.sessions = session.New(c.HistoryStore, c.HistoryPolicy)
	c.hist.path = filepath.Join(filepath.Dir(path), storage.FileName)
	c.hist.disabled = opts.DisableHistory
	if !opts.DisableHistory {
		c.openHistory(cfg.History)
		c.startPruning()
	}
	return c, nil
}

// Connections returns the connection profile manager.
func (c *Core) Connections() *connection.Manager { return c.connections }

// Pool returns the open-connection pool.
func (c *Core) Pool() *connection.Pool { return c.pool }

// Parser returns the T-SQL parser. Parse returns parser.ErrUnavailable when it cannot run.
func (c *Core) Parser() parser.Parser { return c.parser }

// Schema returns the metadata reader for the configured dialect.
func (c *Core) Schema() schema.Reader { return c.schema }

// ExecutionLimits returns the configured limits for user queries.
func (c *Core) ExecutionLimits() executor.Limits {
	e := c.Config().Execution
	return executor.Limits{
		Timeout:  time.Duration(e.TimeoutSeconds) * time.Second,
		MaxRows:  e.MaxRows,
		MaxBytes: int64(e.MaxResultMB) << 20,
	}
}

// ExecutionPolicy returns the session-guard policy from the settings (read-only mode is off
// only when the settings turn it off, or the process was started with Options.AllowWrites).
func (c *Core) ExecutionPolicy() executor.Policy {
	e := c.Config().Execution
	return executor.Policy{
		ReadOnly:    e.ReadOnly && !c.allowWrites,
		LockTimeout: time.Duration(e.LockTimeoutSeconds) * time.Second,
	}
}

// Execute runs a script on a connected profile and streams the results to sink. A script with
// GO separators is split into batches by the parser and runs batch by batch on one session.
// Result rows are never logged; the SQL text is logged only at debug level when
// logging.logSqlText is on.
func (c *Core) Execute(ctx context.Context, connectionID string, req executor.Request, sink executor.Sink) executor.Summary {
	ctx, done := c.Begin(ctx)
	defer done()
	db, err := c.pool.DB(connectionID)
	if err != nil {
		return failedSummary("Connect to a server first.")
	}
	// The policy always comes from the settings, never from the caller: a caller that forgot
	// to set it would otherwise get the zero value, which allows writes.
	req.Policy = c.ExecutionPolicy()
	if req.Policy.ReadOnly {
		// Execution policy layer 1: nothing reaches the server unless the parser could check
		// every statement. The same parse splits the script into batches.
		batches, refused := c.checkReadOnly(ctx, req)
		if refused != nil {
			if refused.Outcome == executor.OutcomeRefused {
				c.log.Info("read-only mode refused a script", "profile_id", connectionID,
					"refusals", len(refused.Refusals), "reason", refused.Error)
			}
			return *refused
		}
		if len(req.Batches) == 0 {
			req.Batches = batches
		}
	} else if len(req.Batches) == 0 {
		batches, err := c.splitBatches(ctx, req.SQL)
		if err != nil {
			return failedSummary(err.Error())
		}
		req.Batches = batches
	}
	sum := c.runner.Execute(ctx, db, req, sink)

	attrs := []any{"profile_id", connectionID, "database", req.Database, "outcome", sum.Outcome,
		"elapsed_ms", sum.ElapsedMs, "batches", len(req.Batches), "result_sets", len(sum.ResultSets),
		"rows", sum.TotalRows, "errors", sum.ErrorCount, "guarded", sum.Guard.Active}
	if c.Config().Logging.LogSQLText {
		attrs = append(attrs, "sql", req.SQL)
	}
	c.log.Debug("query executed", attrs...)
	if sum.Outcome == executor.OutcomeFailed {
		c.log.Info("query failed", "profile_id", connectionID, "error", sum.Error)
	}
	if sum.Guard.EndedByBatch {
		c.log.Warn("the batch ended the read-only guard with its own COMMIT or ROLLBACK; later statements were not protected",
			"profile_id", connectionID, "database", req.Database)
	}
	return sum
}

// checkReadOnly parses the script with the QueryModel and applies the read-only statement
// allowlist. It returns the script's batches, or the summary to return instead of running:
// refused (with the reasons) when a statement is not allowed, the script has syntax errors or
// the parser cannot run, and cancelled when ctx ends. Batches given by the caller are checked
// one at a time, with refusal lines mapped to the script.
func (c *Core) checkReadOnly(ctx context.Context, req executor.Request) ([]executor.Batch, *executor.Summary) {
	parts := []executor.Batch{{SQL: req.SQL, Line: 1, Repeat: 1}}
	if len(req.Batches) > 0 {
		parts = req.Batches
	}
	var batches []executor.Batch
	var refusals []executor.Refusal
	for i, p := range parts {
		res, err := c.parser.Parse(ctx, p.SQL, parser.Options{Model: true})
		if err != nil {
			if ctx.Err() != nil {
				s := failedSummary(ctx.Err().Error())
				s.Outcome = executor.OutcomeCancelled
				return nil, &s
			}
			why := "the parser could not read it (" + err.Error() + ")"
			if errors.Is(err, parser.ErrUnavailable) {
				why = "the parser is not available: " + err.Error()
			}
			s := refusedSummary("Read-only mode checks every statement with the T-SQL parser before anything is sent to the server, and "+
				why+". Turn read-only mode off in Settings to run without the check.", nil)
			return nil, &s
		}
		found := security.ReadOnlyRefusals(res)
		if len(req.Batches) > 0 {
			for j := range found {
				found[j].Batch = i
				found[j].Line += p.Line - 1
			}
		}
		refusals = append(refusals, found...)
		batches = append(batches, batchesOf(res)...)
	}
	if len(refusals) > 0 {
		first := refusals[0]
		text := fmt.Sprintf("Read-only mode did not run the script. Line %d: %s", first.Line, first.Reason)
		if first.Statement != "" {
			text = fmt.Sprintf("Read-only mode did not run the script. Line %d, %s: %s", first.Line, first.Statement, first.Reason)
		}
		if len(refusals) > 1 {
			text += fmt.Sprintf(" (and %d more)", len(refusals)-1)
		}
		s := refusedSummary(text, refusals)
		return nil, &s
	}
	if len(batches) == 0 {
		batches = []executor.Batch{{SQL: req.SQL, Line: 1, Repeat: 1}}
	}
	return batches, nil
}

func refusedSummary(reason string, refusals []executor.Refusal) executor.Summary {
	s := failedSummary(reason)
	s.Outcome = executor.OutcomeRefused
	if refusals != nil {
		s.Refusals = refusals
	}
	return s
}

func failedSummary(reason string) executor.Summary {
	return executor.Summary{Outcome: executor.OutcomeFailed, Error: reason,
		ResultSets: []executor.ResultSet{}, RowsAffected: []int64{}, Messages: []executor.Message{}, Batches: []executor.BatchRun{}, Refusals: []executor.Refusal{}}
}

// goLine matches a line that is only a GO separator (optionally with a count). It is used only
// to refuse a script when the parser is unavailable, never to split one: a GO line inside a
// multi-line string or comment would make it refuse a script that needed no splitting, which
// is the safe direction.
var goLine = regexp.MustCompile(`(?im)^[ \t]*GO(?:[ \t]+\d+)?[ \t]*\r?$`)

// splitBatches splits a script at its GO lines using the parser. Batches that hold only
// comments are left out, as SSMS does. When the parser cannot run, a script without GO lines
// runs as one batch, and a script with them is refused rather than sent to the server as one
// batch (which would fail at the first GO).
func (c *Core) splitBatches(ctx context.Context, sql string) ([]executor.Batch, error) {
	res, err := c.parser.Parse(ctx, sql, parser.Options{})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if goLine.MatchString(sql) {
			reason := err.Error()
			if !errors.Is(err, parser.ErrUnavailable) {
				reason = "the parser could not read it (" + reason + ")"
			}
			return nil, fmt.Errorf("this script has GO separators, which need the T-SQL parser to split it into batches, "+
				"and %s. Run the batches one at a time, or remove the GO lines", reason)
		}
		c.log.Debug("running without splitting batches", "reason", err)
		return []executor.Batch{{SQL: sql, Line: 1, Repeat: 1}}, nil
	}
	batches := batchesOf(res)
	if len(batches) == 0 {
		// Only comments or whitespace: send it as it is and let the server answer.
		batches = []executor.Batch{{SQL: sql, Line: 1, Repeat: 1}}
	}
	return batches, nil
}

// openOptions reads the current settings each time a connection is opened.
func (c *Core) openOptions() connection.OpenOptions {
	cfg := c.Config()
	return connection.OpenOptions{
		ConnectTimeout: time.Duration(cfg.Execution.ConnectTimeoutSec) * time.Second,
		AppName:        "Qryvanta " + version.Get().Version,
	}
}

// StartupWarnings returns problems found during startup that the user should see.
func (c *Core) StartupWarnings() []string { return slices.Clone(c.warnings) }

// Logger returns the application logger.
func (c *Core) Logger() *slog.Logger { return c.log.Logger }

// ComponentLogger returns a logger for a third-party component that only records warnings and
// errors (and info while Qryvanta's own level is Debug). The desktop app gives it to Wails so
// routine runtime chatter does not bury Qryvanta's own entries.
func (c *Core) ComponentLogger(name string) *slog.Logger {
	return c.log.ForComponent(name, slog.LevelWarn)
}

// ConfigPath returns the path of the active config file.
func (c *Core) ConfigPath() string { return c.configPath }

// LogPath returns the active log file path, or "" when file logging is disabled.
func (c *Core) LogPath() string { return c.log.Path }

// Config returns a copy of the current configuration.
func (c *Core) Config() config.Config {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cfg
}

// UpdateConfig validates, saves and applies cfg. On error nothing changes.
func (c *Core) UpdateConfig(cfg config.Config) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := config.Save(c.configPath, cfg); err != nil {
		return err
	}
	cfg.SchemaVersion = config.SchemaVersion
	old := c.cfg
	c.cfg = cfg
	c.log.Level.Set(logging.ParseLevel(cfg.Logging.Level))
	if !c.hist.disabled {
		// c.mu is held: history takes the values directly and never calls Config().
		c.applyHistoryConfig(old.History, cfg.History)
	}
	if old.Logging.Level != cfg.Logging.Level {
		c.log.Info("log level changed", "from", old.Logging.Level, "to", cfg.Logging.Level)
	}
	c.log.Info("configuration saved")
	return nil
}

// Close releases resources. It is safe to call more than once.
func (c *Core) Close() error {
	c.closeOnce.Do(func() { c.closeErr = c.close() })
	return c.closeErr
}

// close shuts down in order, each step bounded so a server that stopped answering cannot hold
// the app open: cancel running operations and wait for them (ShutdownTimeout), stop history
// pruning and close the history database, close the pool (ShutdownTimeout), stop the parser
// sidecar, and flush and close the log.
func (c *Core) close() error {
	start := time.Now()
	c.log.Info("qryvanta stopping")
	var errs []error
	if n := c.life.close(ShutdownTimeout); n > 0 {
		c.log.Warn("operations still running at shutdown", "count", n, "waited_ms", ShutdownTimeout.Milliseconds())
		errs = append(errs, fmt.Errorf("%d operations were still running after %s", n, ShutdownTimeout))
	}
	if c.hist.stop != nil {
		close(c.hist.stop)
		<-c.hist.done
	}
	c.hist.mu.Lock()
	c.closeHistoryLocked()
	c.hist.mu.Unlock()

	closed := make(chan error, 1)
	go func() { closed <- c.pool.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			errs = append(errs, fmt.Errorf("close connections: %w", err))
		}
	case <-time.After(ShutdownTimeout):
		c.log.Warn("connections did not close in time", "waited_ms", ShutdownTimeout.Milliseconds())
		errs = append(errs, fmt.Errorf("close connections: still open after %s", ShutdownTimeout))
	}
	if err := c.parser.Close(); err != nil {
		errs = append(errs, fmt.Errorf("close parser: %w", err))
	}
	c.log.Info("qryvanta stopped", "elapsed_ms", time.Since(start).Milliseconds())
	if err := c.log.Close(); err != nil {
		errs = append(errs, fmt.Errorf("close log: %w", err))
	}
	return errors.Join(errs...)
}

// batchesOf converts parsed batches to executor batches.
func batchesOf(res *parser.Result) []executor.Batch {
	batches := make([]executor.Batch, 0, len(res.Batches))
	for _, b := range res.Batches {
		batches = append(batches, executor.Batch{SQL: b.Text, Line: b.Line, Repeat: max(b.Repeat, 1)})
	}
	return batches
}

// completionPlaceholder is inserted at the cursor so half-typed SQL ("SELECT t." or
// "SELECT  FROM t") parses. It is a regular identifier that is not a keyword.
const completionPlaceholder = "qryvanta_cursor"

// CompletionScope returns what the query at a UTF-16 offset can refer to (tables, CTEs,
// derived tables and their columns), for autocomplete. Text being typed often does not parse,
// so when the batch at the cursor has syntax errors it is parsed again with a placeholder
// identifier at the cursor (alone, or as "IS NULL" where a condition is expected), first keeping
// the rest of the text and then without it. When none
// of these parse, Found is false and the editor falls back to its heuristic.
func (c *Core) CompletionScope(ctx context.Context, sql string, offset int) (parser.Scope, error) {
	b := parser.ByteOffsets(sql, offset)[0]
	before, after := sql[:b], sql[b:]
	ph := completionPlaceholder
	sep := " "
	if strings.HasSuffix(before, ".") {
		sep = "" // "t." + "qryvanta_cursor"
	}
	// In a WHERE, ON or HAVING the placeholder alone is not a condition, hence the IS NULL forms.
	at := offset + len(sep)
	attempts := []struct {
		text   string
		offset int
	}{
		{sql, offset},
		{before + sep + ph + " " + after, at},
		{before + sep + ph + " IS NULL " + after, at},
		{before + sep + ph, at},
		{before + sep + ph + " IS NULL", at},
	}
	for _, a := range attempts {
		res, err := c.parser.Parse(ctx, a.text, parser.Options{Model: true})
		if err != nil {
			return parser.Scope{}, err
		}
		if batchParsed(res, a.offset) {
			return parser.ScopeAt(res, a.offset, ph), nil
		}
	}
	return parser.Scope{}, nil
}

// batchParsed reports whether the batch containing offset parsed without syntax errors.
func batchParsed(res *parser.Result, offset int) bool {
	for _, d := range res.Diagnostics {
		for _, bt := range res.Batches {
			if offset >= bt.Offset && offset <= bt.Offset+bt.Length && d.Offset >= bt.Offset && d.Offset <= bt.Offset+bt.Length {
				return false
			}
		}
	}
	for _, bt := range res.Batches {
		if offset >= bt.Offset && offset <= bt.Offset+bt.Length {
			return len(bt.Statements) > 0
		}
	}
	return false
}
