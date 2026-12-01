import { FileDown, Play } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { PlanView } from "@/features/plan/PlanView";
import { StructureView } from "@/features/structure/StructureView";
import {
  backend,
  type PlanInfo,
  type QueryStructure,
  type RecordedPlan,
  type RecordedSession,
  type ReportFormat,
  type SessionRecord,
} from "@/services/backend";
import type { Run } from "@/stores/execution-store";

export interface SessionDialogProps {
  sessionId: string;
  onClose: () => void;
  onRerun: (session: SessionRecord) => void;
}

const fmt = new Intl.NumberFormat("en-US");

/** A recorded run's plans as PlanView reads them; the graphs come from the history. */
function recordedRun(id: string, plans: RecordedPlan[]): Run {
  return {
    runId: `history:${id}`,
    tabId: "",
    connectionId: "",
    database: "",
    status: "finished",
    startedAt: 0,
    finishedAt: 0,
    lineOffset: 0,
    batches: [],
    resultSets: [],
    messages: [],
    plan: (plans[0]?.mode ?? "") as Run["plan"],
    plans: plans.map((p, index) => ({ index, mode: p.mode, batch: p.batch, execution: 1, statement: 1, bytes: p.xml.length }) as PlanInfo),
    summary: null,
    error: null,
  } as Run;
}

/**
 * A recorded session, read-only and exactly as it was recorded: its SQL and runs, the findings
 * with their evidence, the probes' results, the plans, and the query structure with its row
 * counts. Nothing is recomputed: nothing here runs against a server.
 */
const reportFormats: { value: ReportFormat; label: string; hint: string }[] = [
  { value: "md", label: "Markdown (.md)", hint: "For tickets and pull requests" },
  { value: "html", label: "HTML (.html)", hint: "One self-contained, printable file" },
  { value: "json", label: "JSON (.json)", hint: "The versioned report schema, for tools" },
];

const accessLabel: Record<string, string> = {
  read_only: "read-only",
  may_write: "may write",
  can_write: "can write",
  unknown: "unknown",
};

export function SessionDialog({ sessionId, onClose, onRerun }: SessionDialogProps) {
  const [detail, setDetail] = useState<RecordedSession | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [title, setTitle] = useState("");
  const [note, setNote] = useState("");
  const [saved, setSaved] = useState<string | null>(null);

  useEffect(() => {
    let current = true;
    backend
      .historySession(sessionId)
      .then((r) => {
        if (!current) return;
        if (r.error || !r.detail) {
          setError(r.error || "The session could not be read.");
          return;
        }
        setDetail(r.detail);
        setTitle(r.detail.session.title);
        setNote(r.detail.session.note);
      })
      .catch((err: unknown) => current && setError(err instanceof Error ? err.message : String(err)));
    return () => {
      current = false;
    };
  }, [sessionId]);

  const session = detail?.session ?? null;
  const diagnosis = detail?.diagnosis ?? null;
  const runPlans = detail?.runs?.[0]?.plans ?? [];
  const diagnosisPlans = diagnosis?.plans ?? [];
  const planSource: "run" | "diagnosis" = runPlans.length > 0 ? "run" : "diagnosis";
  const plans = planSource === "run" ? runPlans : diagnosisPlans;
  const planRun = useMemo(() => recordedRun(sessionId, plans), [sessionId, plans]);
  const structure: QueryStructure | null = detail?.structure
    ? { available: true, reason: "", syntaxErrors: diagnosis?.syntaxErrors ?? 0, graph: detail.structure.graph }
    : null;

  const saveNote = async () => {
    const msg = await backend.setHistoryNote(sessionId, title, note);
    setSaved(msg || "Saved.");
  };

  const [exported, setExported] = useState<{ ok: boolean; text: string } | null>(null);
  const exportReport = async (format: ReportFormat) => {
    setExported(null);
    try {
      const r = await backend.exportHistoryReport(sessionId, format);
      if (r.cancelled) return;
      setExported(r.error ? { ok: false, text: r.error } : { ok: true, text: `Report saved to ${r.path}` });
    } catch (err) {
      setExported({ ok: false, text: err instanceof Error ? err.message : String(err) });
    }
  };
  const server = detail?.connection?.server ?? null;
  const access = detail?.connection?.access ?? null;
  const comparisons = detail?.comparisons ?? [];

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="flex h-[85vh] flex-col gap-0 p-0 sm:max-w-4xl">
        <DialogHeader className="border-b px-5 py-3">
          <DialogTitle className="flex items-center gap-2 text-base">
            {session?.kind === "debug" ? "Debugging session" : "Run"}
            {session && <span className="text-xs font-normal text-muted-foreground">{new Date(session.startedAt).toLocaleString()}</span>}
            {session && (
              <span className="ml-auto flex items-center gap-2">
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button size="sm" variant="outline" className="h-7 gap-1 text-xs">
                      <FileDown className="size-3.5" /> Export report…
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end" className="w-56">
                    {reportFormats.map((f) => (
                      <DropdownMenuItem key={f.value} className="flex-col items-start gap-0 text-xs" onSelect={() => void exportReport(f.value)}>
                        <span>{f.label}</span>
                        <span className="text-[10px] text-muted-foreground">{f.hint}</span>
                      </DropdownMenuItem>
                    ))}
                  </DropdownMenuContent>
                </DropdownMenu>
                {session.hasSql && (
                  <Button size="sm" variant="outline" className="h-7 gap-1 text-xs" onClick={() => onRerun(session)}>
                    <Play className="size-3.5" /> Rerun in a new tab
                  </Button>
                )}
              </span>
            )}
          </DialogTitle>
          <DialogDescription className="text-xs">
            As recorded{session && ` on ${[session.connectionName, session.database].filter(Boolean).join(" · ") || "no connection"}`}. Read-only:
            nothing is recomputed.
          </DialogDescription>
          {exported && (
            <p role={exported.ok ? "status" : "alert"} className={exported.ok ? "text-xs text-muted-foreground" : "text-xs text-destructive"}>
              {exported.text}
            </p>
          )}
        </DialogHeader>
        {error && (
          <p role="alert" className="p-5 text-sm text-destructive">
            {error}
          </p>
        )}
        {detail && session && (
          <Tabs defaultValue="overview" className="flex min-h-0 flex-1 flex-col gap-0">
            <TabsList className="mx-5 mt-2 w-fit">
              <TabsTrigger value="overview">Overview</TabsTrigger>
              {diagnosis && <TabsTrigger value="findings">Findings ({diagnosis.findings?.length ?? 0})</TabsTrigger>}
              {plans.length > 0 && <TabsTrigger value="plan">Plan</TabsTrigger>}
              {structure && <TabsTrigger value="structure">Structure</TabsTrigger>}
            </TabsList>

            <TabsContent value="overview" className="min-h-0 flex-1 space-y-4 overflow-y-auto px-5 py-3 text-xs">
              {session.hasSql ? (
                <pre aria-label="SQL" className="max-h-60 overflow-auto rounded-md border bg-editor p-2 font-mono text-[11px] whitespace-pre-wrap">
                  {session.sql}
                </pre>
              ) : (
                <p className="text-muted-foreground">The SQL text was not stored (Settings &gt; History &gt; Store SQL text).</p>
              )}
              <div className="grid gap-2 sm:grid-cols-[1fr_2fr]">
                <Input aria-label="Title" placeholder="Title" className="h-7 text-xs" value={title} onChange={(e) => setTitle(e.target.value)} />
                <Input aria-label="Note" placeholder="Note" className="h-7 text-xs" value={note} onChange={(e) => setNote(e.target.value)} />
              </div>
              <div className="flex items-center gap-2">
                <Button size="sm" variant="outline" className="h-7 text-xs" onClick={() => void saveNote()}>
                  Save title and note
                </Button>
                {saved && <span aria-live="polite">{saved}</span>}
              </div>
              {(server || access) && (
                <p aria-label="Server" className="text-muted-foreground">
                  {server && [server.name, [server.edition, server.productVersion].filter(Boolean).join(" ")].filter(Boolean).join(" · ")}
                  {server && access && " · "}
                  {access && `write access: ${accessLabel[access.level] ?? access.level}`}
                </p>
              )}
              {comparisons.length > 0 && (
                <p className="text-muted-foreground">
                  {comparisons.length} comparison{comparisons.length === 1 ? "" : "s"} recorded:{" "}
                  {comparisons
                    .map((c) => `${c.left.title} vs ${c.right.title} (${c.result.equal ? "equal" : `${c.result.summary.added} added, ${c.result.summary.removed} removed, ${c.result.summary.changed} changed`})`)
                    .join("; ")}
                </p>
              )}
              {(detail.runs ?? []).length === 0 && <p className="text-muted-foreground">The query was not run (the diagnosis read it only).</p>}
              {(detail.runs ?? []).map((r, i) => (
                <section key={r.id} aria-label={`Run ${i + 1}`} className="space-y-1 rounded-md border p-2">
                  <p>
                    <span className="font-medium">{r.outcome}</span> · {fmt.format(r.rows)} row{r.rows === 1 ? "" : "s"} · {fmt.format(r.elapsedMs)} ms ·{" "}
                    {r.policy.readOnly ? "read-only mode" : "writes allowed"} · timeout {r.policy.timeoutSeconds} s · max {fmt.format(r.policy.maxRows)} rows
                  </p>
                  {r.error && <p className="text-destructive">{r.error}</p>}
                  {(r.resultSets ?? []).map((rs, j) => (
                    <p key={j} className="text-muted-foreground">
                      Result set {j + 1}: {fmt.format(rs.rows)} rows · {(rs.columns ?? []).join(", ")}
                    </p>
                  ))}
                  {(r.messages ?? []).length > 0 && (
                    <ul className="font-mono text-[11px]">
                      {(r.messages ?? []).map((m, j) => (
                        <li key={j} className={m.kind === "error" ? "text-destructive" : "text-muted-foreground"}>
                          {m.text}
                        </li>
                      ))}
                    </ul>
                  )}
                </section>
              ))}
            </TabsContent>

            {diagnosis && (
              <TabsContent value="findings" className="min-h-0 flex-1 space-y-3 overflow-y-auto px-5 py-3 text-xs">
                {(diagnosis.findings ?? []).length === 0 && <p className="text-muted-foreground">No findings.</p>}
                <ul aria-label="Recorded findings" className="space-y-2">
                  {(diagnosis.findings ?? []).map((f, i) => (
                    <li key={i} className="rounded-md border p-2">
                      <p className="text-[11px] text-muted-foreground">
                        {f.severity} · {f.classification} · {f.ruleId} · line {f.span.line}, column {f.span.column}
                      </p>
                      <p className="font-medium">{f.title}</p>
                      <p className="mt-1 whitespace-pre-line">{f.explanation}</p>
                      <ul className="mt-1 space-y-0.5">
                        {(f.evidence ?? []).map((e, j) => (
                          <li key={j}>
                            <span className="text-muted-foreground">{e.kind} evidence: </span>
                            {e.summary}
                            {e.static?.text && <code className="ml-1 rounded bg-muted px-1 font-mono">{e.static.text}</code>}
                          </li>
                        ))}
                      </ul>
                    </li>
                  ))}
                </ul>
                {(diagnosis.results ?? []).length > 0 && (
                  <section aria-label="Probe results">
                    <h3 className="font-medium">Probe results</h3>
                    <ul className="space-y-0.5">
                      {(diagnosis.results ?? []).map((r) => (
                        <li key={r.probeId}>
                          {r.probeId}: {r.error ? `failed: ${r.error}` : r.summary}
                        </li>
                      ))}
                    </ul>
                  </section>
                )}
                {(diagnosis.dismissed ?? []).length > 0 && (
                  <section aria-label="Dismissed findings">
                    <h3 className="font-medium">Dismissed by probes</h3>
                    <ul>
                      {(diagnosis.dismissed ?? []).map((d, i) => (
                        <li key={i}>
                          {d.finding.title}: {d.reason}
                        </li>
                      ))}
                    </ul>
                  </section>
                )}
              </TabsContent>
            )}

            {plans.length > 0 && (
              <TabsContent value="plan" className="min-h-0 flex-1">
                <PlanView
                  run={planRun}
                  loadGraph={(index) => backend.historyPlanGraph(sessionId, planSource, 0, index)}
                  loadXml={async (index) => plans[index]?.xml ?? ""}
                />
              </TabsContent>
            )}

            {structure && (
              <TabsContent value="structure" className="min-h-0 flex-1 overflow-y-auto py-2">
                <StructureView
                  target={{ tabId: `history:${sessionId}`, sql: session.sql, tabText: session.sql, startLine: 1, startColumn: 1, connectionId: "", database: "" }}
                  findings={diagnosis?.findings ?? []}
                  activeTab={null}
                  onRevealRange={() => {}}
                  rowCounts={detail.structure?.overlay ?? null}
                  recorded={structure}
                />
              </TabsContent>
            )}
          </Tabs>
        )}
      </DialogContent>
    </Dialog>
  );
}
