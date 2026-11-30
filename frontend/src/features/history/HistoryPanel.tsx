import { Bug, History as HistoryIcon, Play, RefreshCw, Search, Trash2 } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Input } from "@/components/ui/input";
import { EmptyState } from "@/components/shell/EmptyState";
import { IconButton } from "@/components/shell/IconButton";
import { PanelHeader } from "@/components/shell/PanelHeader";
import { cn } from "@/lib/utils";
import { backend, type HistoryFilter, type SessionRecord } from "@/services/backend";
import { SessionDialog } from "./SessionDialog";

export interface HistoryPanelProps {
  /** Opens the session's SQL in a new tab and runs it there. */
  onRerun: (session: SessionRecord) => void;
  /** Changes when runs finish, so the list refreshes. */
  refreshKey?: unknown;
}

const outcomes = ["", "succeeded", "failed", "truncated", "cancelled", "timedOut", "refused"] as const;

const outcomeClass: Record<string, string> = {
  succeeded: "text-success",
  failed: "text-destructive",
  refused: "text-destructive",
  truncated: "text-warning",
  timedOut: "text-warning",
  cancelled: "text-muted-foreground",
};

/** The session's title, or the first line of its SQL that is not blank or a -- comment. */
export function sessionPreview(s: SessionRecord): string {
  if (s.title) return s.title;
  if (!s.hasSql) return "(SQL not stored)";
  const lines = s.sql.split("\n").map((l) => l.trim());
  return lines.find((l) => l !== "" && !l.startsWith("--")) ?? lines.find((l) => l !== "") ?? "";
}

/**
 * The History panel: recorded runs and debugging sessions, newest first, searchable by SQL text,
 * connection, date and outcome. A session opens read-only, exactly as recorded.
 */
export function HistoryPanel({ onRerun, refreshKey }: HistoryPanelProps) {
  const [filter, setFilter] = useState<HistoryFilter>({ text: "", connection: "", outcome: "", kind: "", from: "", to: "", limit: 200, offset: 0 });
  const [sessions, setSessions] = useState<SessionRecord[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [open, setOpen] = useState<string | null>(null);
  const [deleting, setDeleting] = useState<SessionRecord | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const r = await backend.historyList(filter);
      setSessions(r.sessions ?? []);
      setError(r.error || null);
    } catch (err) {
      setSessions([]);
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, [filter]);

  // Searching waits for typing to pause.
  useEffect(() => {
    const t = setTimeout(() => void load(), 200);
    return () => clearTimeout(t);
  }, [load, refreshKey]);

  const set = (patch: Partial<HistoryFilter>) => setFilter((f) => ({ ...f, ...patch }));

  const remove = async (s: SessionRecord) => {
    const msg = await backend.deleteHistorySession(s.id);
    if (msg) setError(msg);
    if (open === s.id) setOpen(null);
    await load();
  };

  return (
    <section aria-label="History" className="flex h-full flex-col bg-panel">
      <PanelHeader title="History" actions={<IconButton icon={RefreshCw} label="Refresh" onClick={() => void load()} disabled={loading} />} />
      <div className="space-y-1.5 border-b px-2 pb-2">
        <div className="relative">
          <Search className="pointer-events-none absolute top-1.5 left-2 size-3.5 text-muted-foreground" />
          <Input
            aria-label="Search SQL text"
            placeholder="Search SQL, title or note"
            className="h-7 pl-7 text-xs"
            value={filter.text}
            onChange={(e) => set({ text: e.target.value })}
          />
        </div>
        <div className="grid grid-cols-2 gap-1.5">
          <Input aria-label="Connection" placeholder="Connection" className="h-7 text-xs" value={filter.connection} onChange={(e) => set({ connection: e.target.value })} />
          <select
            aria-label="Outcome"
            className="h-7 rounded-md border bg-background px-1 text-xs"
            value={filter.outcome}
            onChange={(e) => set({ outcome: e.target.value })}
          >
            {outcomes.map((o) => (
              <option key={o} value={o}>
                {o === "" ? "Any outcome" : o}
              </option>
            ))}
          </select>
          <Input aria-label="From" type="date" className="h-7 text-xs" value={filter.from} onChange={(e) => set({ from: e.target.value })} />
          <Input aria-label="To" type="date" className="h-7 text-xs" value={filter.to} onChange={(e) => set({ to: e.target.value })} />
        </div>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto">
        {error ? (
          <p role="alert" className="p-3 text-xs text-muted-foreground">
            The history is empty here because: {error} Queries still run as usual.
          </p>
        ) : sessions.length === 0 ? (
          <EmptyState icon={HistoryIcon} title={loading ? "Loading…" : "No sessions"}>
            {loading ? "" : "Runs and Execute with debugging sessions appear here once they finish."}
          </EmptyState>
        ) : (
          <ul aria-label="Sessions">
            {sessions.map((s) => (
              <li key={s.id} className="group border-b">
                <div className="flex items-start gap-1 px-2 py-1.5 hover:bg-accent/50">
                  <button type="button" className="min-w-0 flex-1 text-left" onClick={() => setOpen(s.id)} aria-label={`Open ${sessionPreview(s)}`}>
                    <div className="flex items-center gap-1.5 text-[10px] text-muted-foreground">
                      {s.kind === "debug" && <Bug className="size-3" aria-label="Debugging session" />}
                      <span>{new Date(s.startedAt).toLocaleString()}</span>
                      {s.outcome && <span className={cn(outcomeClass[s.outcome])}>{s.outcome}</span>}
                      {s.findings > 0 && <span className="text-warning">{s.findings} finding{s.findings === 1 ? "" : "s"}</span>}
                    </div>
                    <div className="truncate font-mono text-[11px]">{sessionPreview(s)}</div>
                    <div className="truncate text-[10px] text-muted-foreground">
                      {[s.connectionName, s.database].filter(Boolean).join(" · ") || "No connection"}
                    </div>
                  </button>
                  <div className="flex shrink-0 opacity-0 group-hover:opacity-100 focus-within:opacity-100">
                    {s.hasSql && <IconButton icon={Play} label={`Rerun ${sessionPreview(s)} in a new tab`} onClick={() => onRerun(s)} />}
                    <IconButton icon={Trash2} label={`Delete ${sessionPreview(s)}`} onClick={() => setDeleting(s)} />
                  </div>
                </div>
              </li>
            ))}
          </ul>
        )}
      </div>
      {open && <SessionDialog sessionId={open} onClose={() => setOpen(null)} onRerun={onRerun} />}
      <AlertDialog open={deleting !== null} onOpenChange={(o) => !o && setDeleting(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete this session?</AlertDialogTitle>
            <AlertDialogDescription>
              {deleting && sessionPreview(deleting)} — its runs, findings, probes and plans are deleted from the history. This cannot be undone.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                const s = deleting;
                setDeleting(null);
                if (s) void remove(s);
              }}
            >
              Delete
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  );
}
