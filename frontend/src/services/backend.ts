/**
 * The only module that talks to the Go backend. Components and stores import from here,
 * never from ../bindings directly, so the transport can change without touching the UI.
 */
import { Events } from "@wailsio/runtime";
import { QryvantaCloseRequested, QryvantaDiagnosis, QryvantaExecution, QryvantaProbe } from "../../bindings/events";
import {
  AnalysisService,
  CompareService,
  HistoryService,
  AppService,
  ConnectionService,
  FileService,
  QueryService,
  SchemaService,
  WindowService,
} from "../../bindings/github.com/TuanFaied/qryvanta/internal/desktop";
import type { BatchRun, Column as ResultColumn, Message, Refusal, Summary, Value } from "../../bindings/github.com/TuanFaied/qryvanta/internal/executor/models";
import type { Diagnostic, Scope, ScopeSource } from "../../bindings/github.com/TuanFaied/qryvanta/internal/parser/models";
import { Outcome } from "../../bindings/github.com/TuanFaied/qryvanta/internal/executor/models";
import type { RuleFailure } from "../../bindings/github.com/TuanFaied/qryvanta/internal/analyzer/models";
import type { MetadataStatus, StepEvent, UnresolvedTable } from "../../bindings/github.com/TuanFaied/qryvanta/internal/app/models";
import type {
  Dismissal,
  Param as ProbeParam,
  Probe,
  Result as ProbeResult,
} from "../../bindings/github.com/TuanFaied/qryvanta/internal/instrumentation/models";
import type { Correction, Evidence, Finding, Span } from "../../bindings/github.com/TuanFaied/qryvanta/internal/diagnostics/models";
import { Classification, EvidenceKind, Severity } from "../../bindings/github.com/TuanFaied/qryvanta/internal/diagnostics/models";
import type {
  Analysis,
  DiagnosisEvent,
  NodeGap,
  PlanGraph,
  PlanInfo,
  CompareOptions,
  Comparison,
  HistoryFilter,
  HistoryResult,
  SessionDetail,
  ExportResult,
  SessionList,
  ProbeEvent,
  ProbeRun,
  QueryStructure,
  RowCounts,
  ExecutionEvent,
  SyntaxCheck,
  FileDocument,
  MetadataError,
  OpenFileResult,
  SaveFileResult,
} from "../../bindings/github.com/TuanFaied/qryvanta/internal/desktop/models";
import { Encoding } from "../../bindings/github.com/TuanFaied/qryvanta/internal/sqlfile/models";
import type { Status as ParserStatus } from "../../bindings/github.com/TuanFaied/qryvanta/internal/parser/models";
import type { Column, Database, $Object as SchemaObject } from "../../bindings/github.com/TuanFaied/qryvanta/internal/schema/models";
import { ObjectKind } from "../../bindings/github.com/TuanFaied/qryvanta/internal/schema/models";
import type {
  AppInfo,
  ConnectionDTO,
  ConnectionError,
  ConnectionInput,
  SaveConfigResult,
} from "../../bindings/github.com/TuanFaied/qryvanta/internal/desktop/models";
import { ErrorCode, PasswordAction } from "../../bindings/github.com/TuanFaied/qryvanta/internal/desktop/models";
import type { Config } from "../../bindings/github.com/TuanFaied/qryvanta/internal/config/models";
import { KeywordCase, LogLevel, Theme } from "../../bindings/github.com/TuanFaied/qryvanta/internal/config/models";
import type { Formatting } from "../../bindings/github.com/TuanFaied/qryvanta/internal/config/models";
import type { Profile, ServerInfo, WriteAccess } from "../../bindings/github.com/TuanFaied/qryvanta/internal/connection/models";
import { AccessLevel, AuthMethod, EncryptMode } from "../../bindings/github.com/TuanFaied/qryvanta/internal/connection/models";

export type { AppInfo, Config, ConnectionDTO, ConnectionError, ConnectionInput, Profile, SaveConfigResult, ServerInfo };
export type { Column, Database, MetadataError, SchemaObject, WriteAccess };
export type { FileDocument, Formatting, OpenFileResult, SaveFileResult };
export type { BatchRun, Diagnostic, ExecutionEvent, Message, Refusal, ResultColumn, Scope, ScopeSource, Summary, SyntaxCheck, Value };
export type { ParserStatus };
export type { Analysis, Correction, Evidence, Finding, MetadataStatus, RuleFailure, Span, UnresolvedTable };
export type { Dismissal, Probe, ProbeParam, ProbeResult, ProbeRun };
export type { DiagnosisEvent, StepEvent };
export type { PlanInfo };
export type { NodeGap, PlanGraph };
export type { QueryStructure, ProbeEvent, RowCounts };
export type { CompareOptions, Comparison, HistoryResult };
export type { HistoryStatus } from "../../bindings/github.com/TuanFaied/qryvanta/internal/app/models";
export type { ExportResult, HistoryFilter, SessionDetail, SessionList };

/** A report format: JSON (the versioned report schema), Markdown or HTML. */
export type ReportFormat = "json" | "md" | "html";
export type {
  Detail as RecordedSession,
  Diagnosis as RecordedDiagnosis,
  PlanDoc as RecordedPlan,
  RunRecord as RecordedRun,
  SessionRecord,
  Structure as RecordedStructure,
} from "../../bindings/github.com/TuanFaied/qryvanta/internal/session/models";
export type {
  AlignedRow,
  ColumnPair as ComparedColumn,
  DuplicateKey,
  Result as ComparisonResult,
  Summary as ComparisonSummary,
} from "../../bindings/github.com/TuanFaied/qryvanta/internal/compare/models";
export type {
  Change as RowChange,
  Count as RowCount,
  Overlay as RowCountOverlay,
  Statement as RowCountStatement,
  Step as RowCountStep,
} from "../../bindings/github.com/TuanFaied/qryvanta/internal/rowcount/models";
export type {
  Edge as StructureEdge,
  Graph as StructureGraph,
  Node as StructureNode,
  Statement as StructureStatement,
} from "../../bindings/github.com/TuanFaied/qryvanta/internal/querygraph/models";
export type {
  Clause as PlanClause,
  Column as PlanColumn,
  Estimates as PlanEstimates,
  Actuals as PlanActuals,
  $Object as PlanObject,
  Operator as PlanOperator,
  Plan,
  Predicate as PlanPredicate,
  Statement as PlanStatement,
  Warning as PlanWarning,
} from "../../bindings/github.com/TuanFaied/qryvanta/internal/plan/models";
/** Execution plans a run asks for: none, estimated (compile only) or actual (run and capture). */
export type PlanMode = "" | "estimated" | "actual";
export { Classification, EvidenceKind, Severity };
export { Outcome };
export { AccessLevel, AuthMethod, EncryptMode, Encoding, ErrorCode, KeywordCase, LogLevel, ObjectKind, PasswordAction, Theme };

/** A metadata call's result: data, or the error to show on the tree node. */
export interface MetadataResult<T> {
  data: T;
  error: MetadataError | null;
}

/** Replaces the nulls Go sends for empty lists. */
function normalizeAnalysis(res: Analysis): Analysis {
  return {
    ...res,
    findings: (res.findings ?? []).map((f) => ({ ...f, evidence: f.evidence ?? [] })),
    failures: res.failures ?? [],
    metadata: {
      checked: res.metadata?.checked ?? false,
      reason: res.metadata?.reason ?? "",
      unresolved: res.metadata?.unresolved ?? [],
    },
    probes: (res.probes ?? []).map((p) => ({ ...p, params: p.params ?? [], findings: p.findings ?? [] })),
    steps: res.steps ?? [],
  };
}

/** Normalised result of saving settings. */
export interface SaveResult {
  ok: boolean;
  config: Config;
  fieldErrors: Record<string, string>;
}

export interface SaveConnectionResult {
  ok: boolean;
  connection: ConnectionDTO | null;
  fieldErrors: Record<string, string>;
}

export interface TestConnectionResult {
  ok: boolean;
  server: ServerInfo;
  latencyMs: number;
  access: WriteAccess | null;
  error: ConnectionError | null;
  fieldErrors: Record<string, string>;
}

export interface ConnectResult {
  ok: boolean;
  server: ServerInfo;
  error: ConnectionError | null;
}

function toErrorMessage(err: unknown): string {
  if (err instanceof Error) return err.message;
  if (typeof err === "string") return err;
  return "Unexpected error from the Qryvanta backend.";
}

/** Error raised when a backend call fails. The message is safe to show to the user. */
export class BackendError extends Error {
  constructor(operation: string, cause: unknown) {
    super(`${operation}: ${toErrorMessage(cause)}`);
    this.name = "BackendError";
  }
}

async function call<T>(operation: string, fn: () => Promise<T>): Promise<T> {
  try {
    return await fn();
  } catch (err) {
    throw new BackendError(operation, err);
  }
}

function cleanErrors(errors: { [k: string]: string | undefined } | null | undefined): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(errors ?? {})) {
    if (v !== undefined) out[k] = v;
  }
  return out;
}

/** A backend call that can be cancelled; cancelling also cancels the Go context. */
interface Cancellable<T> extends Promise<T> {
  cancel(): void;
}

/** Runs a cancellable binding, cancelling it when signal aborts. */
function withSignal<T>(promise: Cancellable<T>, signal?: AbortSignal): Promise<T> {
  if (!signal) return promise;
  if (signal.aborted) promise.cancel();
  else signal.addEventListener("abort", () => promise.cancel(), { once: true });
  return promise;
}

/** The plan Execute with debugging reads: none, an estimated one, or the actual plan of a run. */
export interface DebugPlan {
  mode: "" | "estimated" | "actual";
  /** The query run Execute with debugging started: its actual plan is used in mode "actual",
   * and the diagnosis is recorded in the history with it, as one debugging session. */
  runId?: string;
}

export const backend = {
  getAppInfo: (): Promise<AppInfo> =>
    call("Load application info", async () => {
      const info = await AppService.Info();
      return { ...info, startupWarnings: info.startupWarnings ?? [] };
    }),

  getConfig: (): Promise<Config> => call("Load settings", () => AppService.GetConfig()),

  getDefaultConfig: (): Promise<Config> => call("Load default settings", () => AppService.DefaultConfig()),

  saveConfig: (config: Config): Promise<SaveResult> =>
    call("Save settings", async () => {
      const res = await AppService.UpdateConfig(config);
      return { ok: res.ok, config: res.config, fieldErrors: cleanErrors(res.fieldErrors) };
    }),

  openLogFolder: (): Promise<void> => call("Open log folder", () => AppService.OpenLogFolder()),

  /** Starts the T-SQL parser if needed and reports whether it works. */
  parserStatus: (): Promise<ParserStatus> => call("Check the parser", () => AppService.ParserStatus()),

  listConnections: (): Promise<ConnectionDTO[]> =>
    call("Load connections", async () => (await ConnectionService.List()) ?? []),

  saveConnection: (input: ConnectionInput): Promise<SaveConnectionResult> =>
    call("Save connection", async () => {
      const res = await ConnectionService.Save(input);
      return { ok: res.ok, connection: res.connection, fieldErrors: cleanErrors(res.fieldErrors) };
    }),

  deleteConnection: (id: string): Promise<void> => call("Delete connection", () => ConnectionService.Delete(id)),

  testConnection: (input: ConnectionInput, signal?: AbortSignal): Promise<TestConnectionResult> =>
    call("Test connection", async () => {
      const res = await withSignal(ConnectionService.Test(input), signal);
      return { ...res, fieldErrors: cleanErrors(res.fieldErrors) };
    }),

  connect: (id: string, signal?: AbortSignal): Promise<ConnectResult> =>
    call("Connect", () => withSignal(ConnectionService.Connect(id), signal)),

  disconnect: (id: string): Promise<void> => call("Disconnect", () => ConnectionService.Disconnect(id)),

  checkWriteAccess: (id: string, database: string): Promise<WriteAccess> =>
    call("Check write access", async () => {
      const res = await ConnectionService.CheckWriteAccess(id, database);
      return res
        ? { ...res, reasons: res.reasons ?? [] }
        : { database, level: AccessLevel.AccessUnknown, reasons: [], error: "No result" };
    }),

  listDatabases: (connectionId: string): Promise<MetadataResult<Database[]>> =>
    call("Load databases", async () => {
      const res = await SchemaService.Databases(connectionId);
      return { data: res.databases ?? [], error: res.error };
    }),

  listObjects: (connectionId: string, database: string): Promise<MetadataResult<SchemaObject[]>> =>
    call("Load objects", async () => {
      const res = await SchemaService.Objects(connectionId, database);
      return { data: res.objects ?? [], error: res.error };
    }),

  listColumns: (connectionId: string, database: string, schema: string, object: string): Promise<MetadataResult<Column[]>> =>
    call("Load columns", async () => {
      const res = await SchemaService.Columns(connectionId, database, schema, object);
      return { data: res.columns ?? [], error: res.error };
    }),

  /** Shows the native open dialog and reads the chosen .sql file. */
  openFile: (): Promise<OpenFileResult> => call("Open file", () => FileService.Open()),

  /** Saves to a file that was opened or chosen with Save As earlier. An empty encoding means UTF-8 with BOM. */
  saveFile: (path: string, content: string, encoding: Encoding | ""): Promise<SaveFileResult> =>
    call("Save file", () => FileService.Save(path, content, encoding as Encoding)),

  /** Shows the native save dialog and writes the file. */
  saveFileAs: (suggestedName: string, content: string, encoding: Encoding | ""): Promise<SaveFileResult> =>
    call("Save file", () => FileService.SaveAs(suggestedName, content, encoding as Encoding)),

  /** Tells the backend whether closing the window would lose work. */
  setUnsavedChanges: (unsaved: boolean): Promise<void> =>
    call("Track unsaved changes", () => WindowService.SetUnsavedChanges(unsaved)),

  /** Closes the window without asking about unsaved changes again. */
  closeWindow: (): Promise<void> => call("Close window", () => WindowService.Close()),

  /**
   * Runs sql on a connection. Results arrive as execution events tagged with runId (see
   * onExecutionEvent); the promise resolves with the summary when the run has ended.
   */
  execute: (runId: string, connectionId: string, database: string, sql: string, plan: PlanMode = ""): Promise<Summary> =>
    call("Execute", () => QueryService.Execute(runId, connectionId, database, sql, plan)),

  /**
   * A plan of a recent run as an operator graph, linked to the run's SQL where unambiguous.
   * error is set when it cannot be shown (no longer kept, unsupported version).
   */
  /** Whether the local history database is on and working, and how much it holds. */
  historyStatus: () => call("Read the history status", () => HistoryService.Status()),

  /** Sessions in the history, newest first; error explains an empty list (history off, damaged). */
  historyList: (filter: HistoryFilter): Promise<SessionList> =>
    call("Read the history", async () => {
      const r = await HistoryService.List(filter);
      return { ...r, sessions: r.sessions ?? [] };
    }),

  /** A session exactly as it was recorded (nothing is recomputed). */
  historySession: (id: string): Promise<SessionDetail> =>
    call("Open the session", async () => {
      const r = await HistoryService.Get(id);
      const d = r.detail;
      if (!d) return r;
      const diagnosis = d.diagnosis
        ? {
            ...d.diagnosis,
            findings: (d.diagnosis.findings ?? []).map((f) => ({ ...f, evidence: f.evidence ?? [] })),
            dismissed: d.diagnosis.dismissed ?? [],
            probes: d.diagnosis.probes ?? [],
            results: d.diagnosis.results ?? [],
            steps: d.diagnosis.steps ?? [],
            plans: d.diagnosis.plans ?? [],
          }
        : null;
      const runs = (d.runs ?? []).map((run) => ({
        ...run,
        resultSets: run.resultSets ?? [],
        messages: run.messages ?? [],
        plans: run.plans ?? [],
        samples: run.samples ?? [],
      }));
      return { ...r, detail: { ...d, runs, diagnosis, comparisons: d.comparisons ?? [] } };
    }),

  /** Deletes one session; returns an error message, or "" when it was deleted. */
  deleteHistorySession: (id: string): Promise<string> => call("Delete the session", () => HistoryService.Delete(id)),

  /** Sets a session's title and note; returns an error message, or "". */
  setHistoryNote: (id: string, title: string, note: string): Promise<string> =>
    call("Save the note", () => HistoryService.SetNote(id, title, note)),

  /** A recorded plan as a graph: source "run" (plan index of run runIndex) or "diagnosis". */
  historyPlanGraph: (id: string, source: "run" | "diagnosis", runIndex: number, index: number): Promise<PlanGraph> =>
    call("Show the plan", async () => {
      const g = await HistoryService.PlanGraph(id, source, runIndex, index);
      return { ...g, gaps: g.gaps ?? [] };
    }),

  /** Deletes all history and compacts the file. */
  clearHistory: (): Promise<HistoryResult> => call("Clear history", () => HistoryService.Clear()),

  /** Renames the history file (kept, never deleted) and starts a new, empty one. */
  moveHistoryAside: (): Promise<HistoryResult> => call("Move the history file aside", () => HistoryService.MoveAside()),

  /**
   * Exports a recorded session as a report (json, md or html) through a save dialog. Errors and
   * cancelling are data.
   */
  exportHistoryReport: (id: string, format: ReportFormat): Promise<ExportResult> =>
    call("Export the report", () => HistoryService.ExportReport(id, format)),

  /**
   * Compares two result sets exactly (architecture D6a) and aligns every row for the viewer. The
   * rows go to the backend for the comparison only. The comparison is recorded with the left run's
   * session (its counts; its differing rows only when result samples are on).
   */
  compareResults: (
    left: { columns: ResultColumn[]; rows: Value[][]; truncated: boolean; runId?: string; title?: string },
    right: { columns: ResultColumn[]; rows: Value[][]; truncated: boolean; runId?: string; title?: string },
    options: CompareOptions,
  ): Promise<Comparison> =>
    call("Compare the results", async () => {
      const side = (s: typeof left) => ({ ...s, runId: s.runId ?? "", title: s.title ?? "" });
      const c = await CompareService.Compare(side(left), side(right), options);
      const r = c.result;
      return {
        ...c,
        result: {
          ...r,
          incomplete: r.incomplete ?? [],
          columns: r.columns ?? [],
          onlyLeft: r.onlyLeft ?? [],
          onlyRight: r.onlyRight ?? [],
          rows: r.rows ?? [],
          duplicateKeys: r.duplicateKeys ?? [],
          notes: r.notes ?? [],
          aligned: r.aligned ?? [],
        },
      };
    }),

  /** Key columns to suggest when both queries read the same table (from its keys); empty when none. */
  suggestCompareKeys: (
    connectionId: string,
    database: string,
    leftSql: string,
    rightSql: string,
    leftColumns: string[],
    rightColumns: string[],
  ): Promise<string[]> =>
    call("Suggest key columns", async () => (await CompareService.SuggestKeys(connectionId, database, leftSql, rightSql, leftColumns, rightColumns)) ?? []),

  /** The logical structure (clause order) of the queries in sql, for the Structure view. */
  queryStructure: (sql: string, signal?: AbortSignal): Promise<QueryStructure> =>
    call("Show the query structure", async () => {
      const res = await withSignal(AnalysisService.Structure(sql), signal);
      const statements = (res.graph.statements ?? []).map((st) => ({ ...st, nodes: st.nodes ?? [], edges: st.edges ?? [] }));
      return { ...res, graph: { ...res.graph, statements } };
    }),

  /**
   * The row-count overlay of an analysis: each logical step's rows and where the count comes
   * from (probe, actual plan, estimate), or unavailable. Includes probes that finished so far.
   */
  rowCounts: (analysisId: string): Promise<RowCounts> =>
    call("Show row counts", async () => {
      const res = await AnalysisService.RowCounts(analysisId);
      const statements = (res.overlay.statements ?? []).map((st) => ({
        ...st,
        steps: (st.steps ?? []).map((s) => ({ ...s, changes: (s.changes ?? []).map((c) => ({ ...c, findings: c.findings ?? [] })) })),
      }));
      return { ...res, overlay: { statements } };
    }),

  /** Subscribes to "a probe finished" events (the overlay refreshes). Returns an unsubscribe function. */
  onProbeEvent: (handler: (event: ProbeEvent) => void): (() => void) => Events.On(QryvantaProbe, (e) => handler(e.data)),

  planGraph: (runId: string, index: number): Promise<PlanGraph> =>
    call("Show the plan", async () => {
      const res = await QueryService.PlanGraph(runId, index);
      return { ...res, gaps: res.gaps ?? [] };
    }),

  /** Saves showplan XML as a .sqlplan file chosen in a dialog. */
  savePlanAs: (suggestedName: string, xml: string): Promise<SaveFileResult> =>
    call("Save the plan", () => FileService.SavePlanAs(suggestedName, xml)),

  /** The showplan XML of a plan of a recent run (SSMS opens it as a .sqlplan file). */
  planXml: (runId: string, index: number): Promise<string> => call("Read the plan", () => QueryService.PlanXML(runId, index)),

  /** Parses a script for the editor's syntax markers. Aborting the signal abandons the check. */
  checkSyntax: (sql: string, signal?: AbortSignal): Promise<SyntaxCheck> =>
    call("Check syntax", async () => {
      const res = await withSignal(QueryService.CheckSyntax(sql), signal);
      return { ...res, diagnostics: res.diagnostics ?? [] };
    }),

  /**
   * What the query at a UTF-16 offset can refer to, from the parser's model, for autocomplete.
   * found is false when the text does not parse (even with a placeholder at the cursor) or the
   * parser is unavailable; the editor then uses its heuristic.
   */
  completionScope: (sql: string, offset: number, signal?: AbortSignal): Promise<Scope> =>
    call("Completion scope", async () => {
      const res = await withSignal(QueryService.CompletionScope(sql, offset), signal);
      return { ...res, sources: res.sources ?? [], ctes: res.ctes ?? [] };
    }),

  /**
   * Runs the diagnostic rules over sql. available is false when the parser cannot run, which is
   * not the same as "no findings". Nothing is executed. With a connected connectionId and a
   * database, the metadata rules read the catalog (keys, types, nullability); otherwise they are
   * skipped and metadata.reason says why.
   */
  analyze: (sql: string, connectionId: string, database: string, signal?: AbortSignal): Promise<Analysis> =>
    call("Analyze", async () => normalizeAnalysis(await withSignal(AnalysisService.Analyze(sql, connectionId, database), signal))),

  /**
   * Execute with debugging: the debugging flow (parse and policy, static rules, metadata rules,
   * plan rules, proposed probes). Each step's status arrives as an onDiagnosisEvent with runId as
   * it happens. Aborting the signal stops the flow; the result then has stopped set and the
   * findings so far. plan "estimated" compiles the SQL for its plan; "actual" uses the plans of
   * the query run planRunId (waiting for it to end), falling back to an estimated plan.
   */
  diagnose: (
    runId: string,
    sql: string,
    connectionId: string,
    database: string,
    plan: DebugPlan,
    signal?: AbortSignal,
  ): Promise<Analysis> =>
    call("Execute with debugging", async () =>
      normalizeAnalysis(
        await withSignal(AnalysisService.Diagnose(runId, sql, connectionId, database, plan.mode, plan.runId ?? ""), signal),
      ),
    ),

  /** Subscribes to diagnosis step statuses. Returns an unsubscribe function. */
  onDiagnosisEvent: (handler: (event: DiagnosisEvent) => void): (() => void) => Events.On(QryvantaDiagnosis, (e) => handler(e.data)),

  /**
   * Runs the probes the user approved, by ID. The backend runs the SQL it generated for the
   * analysis, never SQL from here. Aborting the signal cancels every probe. error is set when the
   * probes could not run at all; each probe's own failure is in its result.
   */
  runProbes: (analysisId: string, probeIds: string[], signal?: AbortSignal): Promise<ProbeRun> =>
    call("Run probes", async () => {
      const res = await withSignal(AnalysisService.RunProbes(analysisId, probeIds), signal);
      return {
        ...res,
        results: (res.results ?? []).map((r) => ({ ...r, values: r.values ?? {} })),
        findings: (res.findings ?? []).map((f) => ({ ...f, evidence: f.evidence ?? [] })),
        dismissed: (res.dismissed ?? []).map((d) => ({ ...d, finding: { ...d.finding, evidence: d.finding.evidence ?? [] } })),
      };
    }),

  /** Forgets the catalog metadata cached for a connection (the explorer was refreshed). */
  forgetMetadata: (connectionId: string): Promise<void> => call("Refresh metadata", () => AnalysisService.ForgetMetadata(connectionId)),

  /** Cancels a run on the server. Its summary still arrives, with outcome "cancelled". */
  cancelRun: (runId: string): Promise<boolean> => call("Cancel execution", () => QueryService.Cancel(runId)),

  /** Subscribes to result streaming. Returns an unsubscribe function. */
  onExecutionEvent: (handler: (event: ExecutionEvent) => void): (() => void) =>
    Events.On(QryvantaExecution, (e) => handler(e.data)),

  /** Calls handler when the user tries to close the window with unsaved changes. */
  onCloseRequested: (handler: () => void): (() => void) => Events.On(QryvantaCloseRequested, () => handler()),
};

export type Backend = typeof backend;
