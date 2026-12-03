# Threat model

This is the threat model that [SECURITY.md](../../SECURITY.md) summarises. It covers the desktop
app and the CLI as of the security review in #83: what Qryvanta protects, where untrusted data
crosses into it, what can go wrong at each crossing, and what stops it. Every threat lists its
mitigation and the tests that check it, or says why the risk is accepted.

The architecture document explains the mechanisms in more detail: execution policy (D5), local
storage and credentials (D7), connecting (D7a), executing (D7c), logging (D8) and the webview's
Content-Security-Policy (D9a).

## What is protected

| Asset | Why it matters |
|---|---|
| **Saved credentials** | SQL Server passwords for the user's connections. Losing one gives access to a database. |
| **SQL text and history** | Queries, probe SQL, plans and findings can describe schemas, business rules and literal values. |
| **Result data** | Rows from the user's databases, shown in the app and optionally kept as samples. |
| **The user's database** | Read-only mode promises that debugging does not change it (no unintended writes). |
| **The user's machine** | The webview renders data from servers; the parser sidecar is a second executable Qryvanta starts. |

## Who and what is not trusted

- **SQL Server.** A server is not trusted to send well-formed data. It may be misconfigured,
  compromised, or not the server the user meant (a typo, DNS, a man in the middle). It controls
  result values, column names, messages, plan XML, metadata names and its own version strings.
- **Scripts.** SQL in the editor or in an opened `.sql` file may come from anywhere: a ticket, a
  colleague, a web page. Running it must not escape read-only mode.
- **Files on disk** may be edited by other programs running as the same user.

Out of scope: an attacker who already runs code as the user, or as an administrator, on the
user's machine. They can read the user's credential store and files, and replace Qryvanta itself.
Qryvanta does not try to protect against them; where a threat depends on that, it is marked as an
accepted risk.

## Trust boundaries

```
             ┌──────────────── user's machine (one Windows user) ─────────────────┐
             │                                                                     │
  .sql file ─┼─B5─▶ ┌────────────┐   B1    ┌────────────────┐  B2   ┌──────────┐   │
             │      │  webview   │◀──────▶│   Go backend   │◀────▶│ parser   │   │
             │      │ (React UI) │bindings│ (app, CLI core)│ stdio │ sidecar  │   │
             │      └────────────┘        └───────┬────────┘       └──────────┘   │
             │                                    │ B4                            │
             │          config, connections, history, logs, reports;             │
             │          Windows Credential Manager                                │
             └────────────────────────────────────┼────────────────────────────────┘
                                                  │ B3 (TDS, encrypted)
                                            SQL Server
```

| Boundary | What crosses it |
|---|---|
| **B1** Webview ↔ Go bindings | Calls from the UI (SQL, settings, connection settings, file and session actions); results, messages, plans and session data back. |
| **B2** Go ↔ parser sidecar | SQL text out; the parse model, statement effects and diagnostics back. The read-only check depends on it. |
| **B3** Go ↔ SQL Server | The login (with the password), queries and probes out; results, messages, plans, metadata and server info back. |
| **B4** Local files | Config, connection profiles, the history database, logs, saved files and reports; passwords in Windows Credential Manager. |
| **B5** Opened `.sql` files | Script text from outside, loaded into the editor (and run through the CLI's `--file`). |

## Threats and mitigations

STRIDE is used as a checklist: **S**poofing, **T**ampering, **R**epudiation, **I**nformation
disclosure, **D**enial of service, **E**levation of privilege. Repudiation does not apply to a
single-user local tool and is not listed.

Status:

- **Mitigated:** enforced in code, with tests.
- **Best effort:** reduces the risk but cannot rule it out; the limits are stated.
- **Accepted:** not mitigated, for the reason given.

### B1: webview ↔ Go bindings

| ID | STRIDE | Threat | Mitigation | Status and tests |
|---|---|---|---|---|
| T-UI-1 | T, E | **Script injection** through result values, column names, server messages, procedure names, plan text or session text, run as code in the webview. | React renders all of it as text: there is no `dangerouslySetInnerHTML`, `innerHTML` or `href` built from data. Monaco gets completion details as plain strings, not Markdown. Plan and structure diagrams (React Flow) render labels as text; their attribution link is hidden, so the app has no external links. Reports escape everything (`html/template`, Markdown escaping). | Mitigated. `ResultGrid.test.tsx` and `MessagesView.test.tsx` "shows hostile … as plain text" (#83); `TestHTMLEscapesSessionTextAndLoadsNothing`, `TestMarkdownEscapesSessionText`. |
| T-UI-2 | I | **Exfiltration** by injected markup or script: sending results or SQL to a remote host. | The production CSP (D9a) allows nothing but the app's own origin: `script-src 'self'` (no inline scripts, no eval), `connect-src 'self'`, `img-src 'self' data:`, `object-src 'none'`, `form-action 'none'`. It is sent as a header and written into `index.html`. The production bundle contains no `eval` or `new Function` (re-checked in #83 with Monaco and React Flow). | Mitigated. `TestSecurityHeadersOnEveryResponse`, `TestProductionPolicyIsStrict`, `csp.test.ts`. |
| T-UI-3 | I | **Reading passwords** through a binding. | No binding returns a password: profiles carry `hasPassword` only, and the stored password is read in Go just before connecting. | Mitigated. `TestSaveCreateAndListNeverReturnPasswords`, `TestConnectionsListShowsProfilesWithoutPasswords` (CLI). |
| T-UI-4 | I, S | **Sending a stored password to another host.** The connection dialog's *Test* and *Save* keep the stored password when the password box is left empty. Before #83, editing the server first sent the stored password to the new server, whether by a typo or by a script in the UI routing the password through Go to a server it controls, around the CSP. | A stored password is bound to the server, port, login and encryption it was saved with (`Profile.SamePasswordTarget`). If any of them changes, or *Trust server certificate* is turned on, *Test* and *Save* ask for the password again instead of sending the stored one. | Mitigated (#83). `TestStoredPasswordIsBoundToItsServerAndLogin`, `TestSamePasswordTarget`, `TestTestDoesNotSendStoredPasswordToAnotherServer`, `ConnectionDialog.test.tsx`. |
| T-UI-5 | T | **Writing arbitrary files** through `FileService.Save(path)`. | `Save` writes only to paths the user chose in a native Open or Save dialog during this session. Plans and reports are saved only through a native Save dialog. | Mitigated. `TestFileServiceSaveRejectsPathsNotChosenByTheUser`, `TestSavePlanAs`, `TestExportReport`. |
| T-UI-6 | E | **Turning read-only mode off** from injected script (`UpdateConfig`), then running writes. | The confirmation is part of the UI, and the UI is trusted to act for the user. T-UI-1 and T-UI-2 keep foreign script out of the webview; a read-only login (D5 layer 3) is the guarantee. | Accepted: anything that runs script in the webview can do what the user can. |
| T-UI-7 | T, E | **The development CSP** (inline scripts, local WebSockets) reaching a release. | Only builds without the `production` tag use `DevelopmentCSP`; release builds use `frontend/csp-production.txt`. | Mitigated. `TestDevelopmentPolicyOnlyRelaxesWhatViteNeeds`, `TestProductionPolicyIsStrict`. |

### B2: Go ↔ parser sidecar

| ID | STRIDE | Threat | Mitigation | Status and tests |
|---|---|---|---|---|
| T-SC-1 | T, E | **A sidecar binary replaced on disk.** It runs as the user and decides what read-only mode sees (statement effects). | The sidecar is started from an absolute path next to the running executable (symlinks resolved), never looked up on `PATH`. It must answer with the right protocol handshake. The installer puts it in the same folder as `qryvanta.exe` (#86): under Program Files, writable only by administrators, for the all-users installer; under `%LOCALAPPDATA%\Programs\Qryvanta`, writable by the user, for the default per-user installer. Signed releases sign the sidecar too. `QRYVANTA_PARSER_PATH` overrides the path for development. | Accepted: whoever can write the install folder (or set the user's environment) can replace `qryvanta.exe` too. `TestStartFailures`, `TestModelIsRequestedAndVersionChecked` check that a program that is not the sidecar is not trusted. |
| T-SC-2 | E | **A parser mistake, or a sidecar of another version,** lets a write through read-only mode. Before #83, a sidecar built before statement effects (#44) reported the same model version without `effects`, and the check took its `INSERT`, `UPDATE` and `DELETE` statements for statements that write nothing. | The check uses effects collected by a visitor over the full ScriptDom tree, not the simplified model. It refuses rather than guesses: syntax errors, missing models, unsupported statements and unknown effect kinds are refused, and so is every script when the parser is unavailable. Since #83 the query model is version 2: the client refuses a sidecar with any other version (read-only mode then runs nothing), and the check refuses a model of another version and any `INSERT`, `UPDATE`, `DELETE`, `MERGE` or `TRUNCATE` whose target is not reported. The session guard (D5 layer 2) rolls back what still gets through. | Mitigated (hard check) with a best-effort second layer. `TestReadOnlyRefuses`, `TestReadOnlyRefusesWhatItCannotCheck` (older model, DML without effects), `TestModelIsRequestedAndVersionChecked` (model 1 sidecar), `TestReadOnlyRefusesWithoutTheParser`, `TestGuardRollsBackWrites`; golden parser tests in `tests/parser`. |
| T-SC-3 | D | **A sidecar that hangs, crashes or floods output.** | Every request has a timeout (5 s) after which the process is restarted; crashes restart it, and a request that finds the process dead is sent to a new one (#84); repeated start failures cool down for 30 s. The sidecar refuses SQL over 16 M characters and request lines over its limit. | Mitigated for hangs and crashes: `TestTimeoutRestartsTheProcess`, `TestCrashMidRequestRestarts`, `TestProcessKilledWhileIdleIsReplacedWithoutFailingTheNextRequest`, `TestMisbehavingSidecarIsRestarted`, `TestMissingExecutableAndCooldown`; the soak test kills the sidecar during a run. Accepted for output size: the client does not bound one response line, because only the sidecar writes to it (T-SC-1). |

### B3: Go ↔ SQL Server

| ID | STRIDE | Threat | Mitigation | Status and tests |
|---|---|---|---|---|
| T-SRV-1 | T | **Unintended writes** from a debugged query or a probe. | Read-only mode (on by default, D5): the statement check refuses writes before anything is sent; the session guard runs everything in a transaction that is always rolled back; probes are generated read-only, checked the same way and run only when approved. Turning read-only mode off needs a confirmation. | Statement check: **hard**. `TestReadOnlyRefusalNeverReachesTheRunner`, `TestReadOnlyChecksCallerBatches`, `TestRunProbesRefusesWhatWasNotApproved`, `TestPlanProbesAppliesTheBudgetAndTheAllowlist`. Session guard: **best effort** (see *Hard guarantees*). `TestGuardRollsBackWrites`, `TestGuardRollsBackAfterErrorsAndCancellation`, `TestGuardReportsCommitInsideBatch`. |
| T-SRV-2 | D | **Huge results** exhausting memory, or **a server that stops answering** holding the app. | Results are streamed in batches of 500 rows and bounded by *Max rows*, *Max result size* and the timeout across the whole script; reaching a limit cancels the query on the server. Binary values are capped at 512 bytes for display. Cleanup after a run has its own 5-second deadline, and shutdown waits at most `app.ShutdownTimeout` per step (#84). | Mitigated. `TestBudgetRows`, `TestExecutorLimits`, `TestTimeoutStopsTheScript`, `TestConvertLongBinaryIsCapped`, `TestServerRestartIsReportedAndTheNextRunReconnects`, `TestCloseCancelsRunningQueriesAndStopsTheParser`, the soak test. Accepted residual: the driver reads one value whole before Qryvanta can count it, so a single huge `nvarchar(max)` value is held in memory once; the timeout still bounds the run. |
| T-SRV-3 | D | **A flood of messages** (`PRINT` in a loop, which read-only mode allows, or a hostile server). Before #83, messages were not bounded by any limit. | A run keeps at most 5,000 messages, each at most 8,000 characters; past that, one notice says the rest are not shown, `Summary.messagesDropped` counts them, and errors are still counted. The script keeps running. | Mitigated (#83). `TestAddMessageCapsCountAndText`, `TestAddMessageTruncatesLongText`, `TestExecutorCapsMessages` (integration). |
| T-SRV-4 | D, T | **Crafted plan XML** (deep nesting, huge documents, entities). | Plans are capped at 32 MB when captured and when parsed, nesting at 2,000 elements; the decoder is strict and Go's `encoding/xml` never resolves external entities or DTDs. Unknown elements are ignored. | Mitigated. `FuzzParse`, `TestParseRejects`, `TestActualPlansWithAnErrorAndTruncation`. |
| T-SRV-5 | S, I | **A spoofed server or man in the middle** capturing the login. | Encryption is mandatory by default (`strict` available) and cannot be turned off, because the login packet carries the password. The certificate is validated unless the profile trusts it, and certificate errors explain that choice. A stored password is not sent once the server or encryption settings change (T-UI-4). | Mitigated. `TestConfigEncryptionModes`, `TestConvertErrorExplainsUntrustedCertificates`. Accepted: *Trust server certificate* is the user's choice for servers with self-signed certificates. |
| T-SRV-6 | T | **Injection** through names and values Qryvanta puts into SQL it generates. | Database names are checked against `sys.databases` and quoted like `QUOTENAME`; object names and probe values are sent as parameters, never spliced in. Connection strings are built with `net/url`, never concatenated. | Mitigated. `TestQuoteIdent`, `TestSchemaMetadata` (hostile names, integration), `TestConfigEscapesSpecialCharacters`. |
| T-SRV-7 | T | **Session state leaking** into pooled connections (`USE`, `SET`, an open transaction). | The original database is restored after every run, the lock timeout reset, and a connection that cannot be restored is discarded. | Mitigated. `TestGuardLeavesPooledSessionsClean`, `TestCancelledActualPlanRestoresTheSession`; `assertDatabase` in the executor integration tests. |

### B4: local files

| ID | STRIDE | Threat | Mitigation | Status and tests |
|---|---|---|---|---|
| T-FS-1 | I | **Passwords on disk** in plain text. | Passwords live only in Windows Credential Manager (`Qryvanta:connection:<id>`). Profiles have no password field; the history schema has no column for one. Deleting a profile deletes its credential first. Uninstalling with *Delete my Qryvanta data too* (`qryvanta-cli data remove`) deletes every saved password, not only the files (#86). | Mitigated. `TestCreateStoresPasswordOnlyInCredentialStore`, `TestPasswordsHaveNoPlaceInTheSchema`, `TestDeleteRemovesProfileAndCredential`, `TestKeyringStore`, `TestRemoveUserDataDeletesPasswordsFilesAndEmptyFolders`. Accepted: other programs running as the same Windows user can read Credential Manager entries (out of scope). |
| T-FS-2 | I | **Secrets in logs.** | A redacting handler masks sensitive keys and `password=` fragments, also in third-party components' logs. Pool errors are scrubbed of the password. Result rows are never logged; SQL text only at debug level with `logging.logSqlText` on. The sidecar writes no SQL to stderr, which is logged at debug level only. | Mitigated. `TestRedactingHandlerMasksSecrets`, `TestComponentLoggerRedactsAndKeepsAttrs`, `TestPoolErrorsNeverContainThePassword`, `TestExecuteUsesLimitsAndNeverLogsRows`. |
| T-FS-3 | I | **Secrets in reports or exports.** | Reports are built only from what sessions record, which never includes the password, connection string or login. Server and driver message text is redacted. | Mitigated. `TestReportsNeverHoldCredentials`, and the integration test of a real session's report. |
| T-FS-4 | I | **Secrets in crash output.** | Analyzer rules that panic are turned into errors. Other panics are logged by Wails through the redacting component logger, or printed by the CLI to stderr; a Go stack trace holds function names and addresses, not argument values. | Accepted: no test can cover every panic message. Nothing that formats a panic message takes credentials. |
| T-FS-5 | T | **Writing outside the config directory.** | App-owned files have fixed paths derived from the OS user directories: `config.json`, `connections.json` and `history.db` in `%AppData%\Qryvanta`, logs in `%LocalAppData%\Qryvanta\logs`. No setting and no UI call can change them. A damaged history is renamed next to itself, never deleted. Other paths are only those the user picks in a native dialog, or passes to the CLI (`--config`, `--out`, `--report`). Writes are atomic (temporary file, then rename). | Mitigated. `TestConnectionsAreStoredNextToConfig`, `TestHistoryOpensNextToTheConfig`, `TestACorruptFileIsReportedAndMovedAside`, `TestFileServiceSaveRejectsPathsNotChosenByTheUser`, `TestWriteFileAtomicCreatesAndReplaces`. |
| T-FS-6 | T | **Tampered local files** (malformed or hostile config, profiles or history). | Files are validated when loaded; a malformed config is refused rather than overwritten, a newer schema is refused, and a damaged history turns history off instead of stopping the app. | Mitigated. `TestValidateReportsEveryInvalidField`, `TestLoadRejectsMalformedJSON`, `TestNewFailsOnCorruptConfigInsteadOfOverwriting`, `TestANewerSchemaIsRefusedNotDowngraded`, `TestADamagedHistoryNeverStopsTheApp`. Accepted: a program running as the user can edit the config to turn read-only mode off (out of scope). |
| T-FS-7 | I | **History disclosing SQL and data.** | Result rows are kept only with *Store result samples* on (off by default, capped). *Store SQL text* off keeps no SQL at all. Retention deletes old sessions, and *Clear history* runs `VACUUM`. Nothing is uploaded. | Mitigated. `TestSavesARunWithoutResultRowsByDefault`, `TestResultSamplesAreCapped`, `TestNoSQLTextWhenTheSettingIsOff`, `TestRetention`, `TestClearDeletesEverythingAndVacuums`. Accepted: the file is not encrypted; it is protected by the user profile's permissions. |

### B5: opened `.sql` files

| ID | STRIDE | Threat | Mitigation | Status and tests |
|---|---|---|---|---|
| T-SQL-1 | E, T | **A script that tries to escape read-only mode:** writes hidden in `OUTPUT INTO`, a CTE target or an alias, `EXEC` and dynamic SQL, `COMMIT` to end the guard, `GO` or keywords inside strings and comments, `USE`, `OPENROWSET`. | Opening a file never runs it. Running it goes through the same statement check as anything typed, on the parsed script, so comments and strings are never statements. `GO` is split by the parser. Transaction statements are refused, and the guard's `@@TRANCOUNT` check is a second line. | Mitigated (hard check). `TestReadOnlyRefuses`, `TestReadOnlyRefusalPositions`, `TestExecuteSplitsScriptsIntoBatchesWithTheParser`, `TestWithoutTheParserScriptsWithGoAreRefused`, `TestGuardReportsCommitInsideBatch`. |
| T-SQL-2 | D | **Huge or unusual files** (a device, a file that keeps growing). | Only regular files are read, at most 16 MB, and the read stops at the limit even if the file grew after it was checked (#83). Undecodable text is reported, not guessed at. | Mitigated. `TestReadRejectsLargeFilesAndFolders`. |

### Dependencies

| ID | STRIDE | Threat | Mitigation | Status and tests |
|---|---|---|---|---|
| T-DEP-1 | all | **Known vulnerabilities** in Go modules, the Go standard library or npm packages. | CI's *Dependency audit* job runs `govulncheck` (on the Windows build, as shipped) and `pnpm audit`, and fails on any vulnerability not accepted in [`.github/audit-allowlist.txt`](../../.github/audit-allowlist.txt). For Go, a vulnerability fails only when the code calls it; for npm, every advisory fails. Each allowlist entry needs a reason and an expiry date, after which CI fails again. The Go toolchain is pinned in `go.mod` (`toolchain`), so CI and release builds use a patched standard library. | Mitigated (#83). `tools/auditcheck` tests. |

## Hard guarantees and best effort

What Qryvanta promises, consistent with D5, `SECURITY.md` and the text in Settings:

| Guarantee | Kind | Limits |
|---|---|---|
| Passwords are kept only in Windows Credential Manager, never sent to the UI, and never written to logs, history or reports. | **Hard** | Programs running as the same user can read the credential store. |
| A stored password is sent only to the server, port and login it was saved for, with encryption no weaker. | **Hard** | Typing the password again sends it wherever the settings point. |
| With read-only mode on, a script is checked before anything is sent; writes to tables, DDL, `EXEC`, dynamic SQL, transaction statements and `USE` are refused, and a script that cannot be checked is refused. | **Hard** | A parser bug could let something through (the guard is the second line). Functions with side effects are not visible to the check. |
| What runs in read-only mode is inside a transaction that is always rolled back. | **Best effort** | Not undone: linked servers, `xp_` procedures, CLR, e-mail, consumed identity and sequence values. A `COMMIT` in the script would end it early (refused by the check; detected and reported). |
| Qryvanta reports whether the login could write. | **Guidance** | Permissions change, and ownership chaining, signed modules and linked servers are not visible. |
| **A read-only database login.** | **The only reliable guarantee** | Set up by the database administrator, outside Qryvanta. |
| The webview runs no scripts but Qryvanta's own and connects nowhere else. | **Hard** | Development builds relax this for hot reload. |
| Nothing is sent anywhere except to the databases the user connects to; no telemetry. | **Hard** | |
| Result rows are not stored unless *Store result samples* is on. | **Hard** | Samples, when on, are capped but contain data. |

## Review findings (#83)

The review checked each mitigation above in code and tests. It found:

| Finding | Severity | Resolution |
|---|---|---|
| A sidecar built before statement effects (#44) still reported query model 1, which the client accepted. Its model has no `effects`, so read-only mode allowed `INSERT`, `UPDATE`, `DELETE`, `MERGE`, `TRUNCATE`, `SELECT INTO` and `OPENQUERY`, leaving only the session guard. The review found this with a stale development build; an installed sidecar comes with its own app (T-SC-2). | High | Fixed: query model version 2, refused by the client and the check when it differs, and DML without a reported target is refused. The versioning rule now raises the version when a field consumers rely on is added. |
| Server messages were not limited: a `PRINT` loop, allowed in read-only mode, or a hostile server could grow a run without bound, in memory, in the UI and in the history (T-SRV-3). | Medium | Fixed: 5,000 messages per run, 8,000 characters each, with a notice and a count of the rest. |
| *Test* and *Save* in the connection dialog sent the stored password to an edited server, which also let script in the UI move a password to another host through Go (T-UI-4). | Medium | Fixed: stored passwords are bound to server, port, login and encryption. |
| CI built with Go 1.26.0, whose standard library has 37 known vulnerabilities that the code reaches, including in `encoding/xml`, `html/template`, `net/http` and `crypto/tls` (T-DEP-1). | High | Fixed: `toolchain go1.26.11` in `go.mod`; `govulncheck` in CI. |
| `monaco-editor` 0.57.0 pins `dompurify` 3.4.15, which has five low-severity advisories (T-DEP-1). Qryvanta gives Monaco no Markdown to sanitise. | Low | Fixed: `dompurify` is overridden to 3.4.17 in `frontend/pnpm-workspace.yaml`; `pnpm audit` in CI. |
| Opening a `.sql` file read it whole before checking its size again, and did not refuse files that are not regular files (T-SQL-2). | Low | Fixed: regular files only, and a bounded read. |
| No test showed that hostile result values and messages render as text (T-UI-1). | Test gap | Fixed: tests added. |
| Dependency vulnerabilities were not checked in CI (T-DEP-1). | Process | Fixed: *Dependency audit* job and allowlist. |

No finding needed a separate issue.

## Keeping this up to date

- A change that adds a boundary (a new process, a network call, a file Qryvanta writes, a binding
  that takes a path or a secret) updates this document in the same pull request.
- A new mitigation names its test here. A risk that is accepted says why.
- An allowlist entry in `.github/audit-allowlist.txt` is an accepted risk: give the reason there,
  and an expiry date no more than 90 days ahead.
