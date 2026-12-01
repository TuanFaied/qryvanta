import { useEffect, useMemo, useState } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { executeQuery } from "@/features/execution/run-query";
import { backend, Outcome, type CompareOptions } from "@/services/backend";
import { useComparisonStore } from "@/stores/comparison-store";
import type { EditorTab } from "@/stores/editor-store";
import { useExecutionStore, type Run } from "@/stores/execution-store";
import type { ComparisonSide } from "./comparison-model";

type Mode = "multiset" | "key" | "columns";

/** A tab's latest finished run with a result set, compared on its first result set. */
export function sideOf(tab: EditorTab, run: Run | null | undefined): ComparisonSide | null {
  const rs = run?.status === "finished" ? run.resultSets[0] : undefined;
  if (!run || !rs) return null;
  return { tabId: tab.id, runId: run.runId, title: tab.title, columns: rs.columns, rows: rs.rows, truncated: run.summary?.outcome === Outcome.OutcomeTruncated };
}

/** Starts a run of a tab's whole text and resolves when it finishes (null when another run of
 * the tab replaced it). */
function runTab(tab: EditorTab): Promise<Run | null> {
  const runId = executeQuery({ tabId: tab.id, connectionId: tab.connectionId!, database: tab.database, sql: tab.content, startLine: 1, startColumn: 1 });
  return new Promise((resolve) => {
    const check = (runs: Record<string, Run>) => {
      const run = runs[tab.id];
      if (!run || run.runId !== runId) {
        resolve(null);
        return true;
      }
      if (run.status !== "finished") return false;
      resolve(run);
      return true;
    };
    if (check(useExecutionStore.getState().runs)) return;
    const unsubscribe = useExecutionStore.subscribe((s) => {
      if (check(s.runs)) unsubscribe();
    });
  });
}

export interface CompareDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** The tab whose result is the left side. */
  leftTab: EditorTab;
  tabs: EditorTab[];
  /** The connection the workbench has open; tabs can be run only on it. */
  activeConnectionId: string | null;
  /** Read-only mode is on: running tabs from here needs no confirmation. */
  readOnly: boolean;
  /** Called when a comparison was made (the workbench shows the Comparison tab). */
  onCompared: () => void;
}

/**
 * Sets up a comparison of the active tab's result with another tab's: which tab, whether to run
 * either first, the mode, key or compared columns, and column mapping.
 */
export function CompareDialog({ open, onOpenChange, leftTab, tabs, activeConnectionId, readOnly, onCompared }: CompareDialogProps) {
  const runs = useExecutionStore((s) => s.runs);
  const others = tabs.filter((t) => t.id !== leftTab.id);
  const [rightId, setRightId] = useState<string>(others[0]?.id ?? "");
  const [runRight, setRunRight] = useState(false);
  const [runLeft, setRunLeft] = useState(false);
  const [mode, setMode] = useState<Mode>("multiset");
  const [keys, setKeys] = useState<string[]>([]);
  const [keysTouched, setKeysTouched] = useState(false);
  const [suggested, setSuggested] = useState<string[]>([]);
  const [columns, setColumns] = useState<string[]>([]);
  const [mapping, setMapping] = useState<Record<string, string>>({});
  const [caseInsensitive, setCaseInsensitive] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);

  const rightTab = others.find((t) => t.id === rightId) ?? null;
  // Memoized on the runs: a new side object every render would re-run the key suggestion.
  const leftRun = runs[leftTab.id];
  const rightRun = rightTab ? runs[rightTab.id] : undefined;
  const left = useMemo(() => sideOf(leftTab, leftRun), [leftTab, leftRun]);
  const right = useMemo(() => (rightTab ? sideOf(rightTab, rightRun) : null), [rightTab, rightRun]);
  const canRun = (t: EditorTab | null) => !!t && readOnly && !!t.connectionId && t.connectionId === activeConnectionId && t.content.trim() !== "";
  const mustRunRight = !right;
  const willRunRight = !!rightTab && (mustRunRight || runRight);
  const leftNames = useMemo(() => (left?.columns ?? []).map((c) => c.name), [left]);
  const rightNames = useMemo(() => (right?.columns ?? []).map((c) => c.name), [right]);
  const unmatched = leftNames.filter((n) => !rightNames.some((r) => r.toLowerCase() === n.toLowerCase()));
  const spareRight = rightNames.filter((r) => !leftNames.some((n) => n.toLowerCase() === r.toLowerCase()));

  // Suggest keys from metadata when both queries read the same table; the user confirms them.
  useEffect(() => {
    setSuggested([]);
    if (!open || !left || !right || !leftTab.connectionId || !rightTab) return;
    let current = true;
    backend
      .suggestCompareKeys(leftTab.connectionId, leftTab.database ?? "", leftTab.content, rightTab.content, leftNames, rightNames)
      .then((k) => {
        if (!current) return;
        setSuggested(k);
        if (!keysTouched && k.length > 0) setKeys(k);
      })
      .catch(() => {});
    return () => {
      current = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- suggestions follow the dialog and the column names; keysTouched and the tabs are read as they are
  }, [open, rightId, leftNames, rightNames]);

  const toggle = (list: string[], name: string) => (list.includes(name) ? list.filter((n) => n !== name) : [...list, name]);

  const compare = async () => {
    setProblem(null);
    setBusy(true);
    try {
      let l = left;
      let r = right;
      if (runLeft && canRun(leftTab)) l = sideOf(leftTab, await runTab(leftTab));
      if (willRunRight && rightTab && canRun(rightTab)) r = sideOf(rightTab, await runTab(rightTab));
      if (!l || !r) {
        setProblem(`${!l ? leftTab.title : rightTab?.title} has no result to compare: run it, or check its messages.`);
        return;
      }
      const options: CompareOptions = {
        keys: mode === "key" ? keys : [],
        columns: mode === "columns" ? columns : [],
        mapping: Object.fromEntries(Object.entries(mapping).filter(([, v]) => v)),
        caseInsensitive,
      };
      const ok = await useComparisonStore.getState().compare(l, r, options);
      if (ok || useComparisonStore.getState().error) {
        onCompared();
        onOpenChange(false);
      }
    } finally {
      setBusy(false);
    }
  };

  const invalid =
    !rightTab ||
    (mustRunRight && !canRun(rightTab)) ||
    (mode === "key" && keys.length === 0) ||
    (mode === "columns" && columns.length === 0) ||
    !left;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Compare results</DialogTitle>
          <DialogDescription>
            Compare the result of {leftTab.title} with another tab’s. Values compare by type (1.0 = 1.00), and NULL equals NULL.
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4 text-sm">
          <section className="space-y-1.5">
            <label className="block font-medium" htmlFor="compare-right">
              Compare with
            </label>
            {others.length === 0 ? (
              <p className="text-xs text-muted-foreground">Open another query tab to compare with.</p>
            ) : (
              <select
                id="compare-right"
                className="h-8 w-full rounded-md border bg-background px-2 text-sm"
                value={rightId}
                onChange={(e) => {
                  setRightId(e.target.value);
                  setMapping({});
                }}
              >
                {others.map((t) => {
                  const s = sideOf(t, runs[t.id]);
                  return (
                    <option key={t.id} value={t.id}>
                      {t.title} — {s ? `latest result: ${s.rows.length.toLocaleString("en-US")} rows` : "no result yet"}
                    </option>
                  );
                })}
              </select>
            )}
            {rightTab && (
              <div className="space-y-1 text-xs">
                <label className="flex items-center gap-2">
                  <input type="checkbox" checked={willRunRight} disabled={mustRunRight || !canRun(rightTab)} onChange={(e) => setRunRight(e.target.checked)} />
                  Run {rightTab.title} {mustRunRight ? "first (it has no result yet)" : "again first"}
                </label>
                <label className="flex items-center gap-2">
                  <input type="checkbox" checked={runLeft} disabled={!canRun(leftTab)} onChange={(e) => setRunLeft(e.target.checked)} />
                  Run {leftTab.title} again too (run both and compare)
                </label>
                {(mustRunRight || runLeft || runRight) && !readOnly && (
                  <p className="text-warning">Running from here needs read-only mode; with it off, run the tabs yourself first.</p>
                )}
                {mustRunRight && readOnly && !canRun(rightTab) && (
                  <p className="text-warning">{rightTab.title} cannot run here: connect it to the open connection first.</p>
                )}
              </div>
            )}
          </section>

          <fieldset className="space-y-1.5">
            <legend className="font-medium">Match rows</legend>
            {(
              [
                ["multiset", "Full rows", "No key: rows compare as multisets, so duplicates count."],
                ["key", "By key", "Match rows by key columns: added, removed and changed rows."],
                ["columns", "Selected columns", "Compare only some columns, as multisets."],
              ] as const
            ).map(([value, label, hint]) => (
              <label key={value} className="flex items-start gap-2 text-xs">
                <input type="radio" name="compare-mode" value={value} checked={mode === value} onChange={() => setMode(value)} className="mt-0.5" />
                <span>
                  <span className="font-medium">{label}</span> <span className="text-muted-foreground">{hint}</span>
                </span>
              </label>
            ))}
          </fieldset>

          {mode === "key" && (
            <fieldset className="space-y-1">
              <legend className="font-medium">Key columns</legend>
              {suggested.length > 0 && (
                <p className="text-xs text-muted-foreground">
                  Suggested: {suggested.join(", ")}, a key of a table both queries read. Check it before comparing.
                </p>
              )}
              <ColumnChecks
                names={leftNames}
                checked={keys}
                onToggle={(n) => {
                  setKeysTouched(true);
                  setKeys((k) => toggle(k, n));
                }}
                label="key"
              />
            </fieldset>
          )}
          {mode === "columns" && (
            <fieldset className="space-y-1">
              <legend className="font-medium">Columns to compare</legend>
              <ColumnChecks names={leftNames} checked={columns} onToggle={(n) => setColumns((c) => toggle(c, n))} label="compare" />
            </fieldset>
          )}

          {right && unmatched.length > 0 && (
            <fieldset className="space-y-1">
              <legend className="font-medium">Columns with different names</legend>
              {unmatched.map((n) => (
                <label key={n} className="flex items-center gap-2 text-xs">
                  <span className="w-32 truncate font-mono">{n}</span>
                  <span className="text-muted-foreground">matches</span>
                  <select
                    aria-label={`Right column for ${n}`}
                    className="h-7 flex-1 rounded-md border bg-background px-1 text-xs"
                    value={mapping[n] ?? ""}
                    onChange={(e) => setMapping((m) => ({ ...m, [n]: e.target.value }))}
                  >
                    <option value="">(not compared)</option>
                    {spareRight.map((r) => (
                      <option key={r} value={r}>
                        {r}
                      </option>
                    ))}
                  </select>
                </label>
              ))}
            </fieldset>
          )}

          <label className="flex items-center gap-2 text-xs">
            <input type="checkbox" checked={caseInsensitive} onChange={(e) => setCaseInsensitive(e.target.checked)} />
            Compare strings ignoring case (by default they compare exactly; collations are not applied)
          </label>
          {problem && (
            <p role="alert" className="text-xs text-destructive">
              {problem}
            </p>
          )}
        </div>
        <DialogFooter>
          <Button variant="ghost" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button disabled={invalid || busy} onClick={() => void compare()}>
            {busy ? "Comparing…" : willRunRight || runLeft ? "Run and compare" : "Compare"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ColumnChecks({ names, checked, onToggle, label }: { names: string[]; checked: string[]; onToggle: (n: string) => void; label: string }) {
  if (names.length === 0) return <p className="text-xs text-muted-foreground">The result has no columns.</p>;
  return (
    <div className="flex flex-wrap gap-x-3 gap-y-1">
      {names.map((n) => (
        <label key={n} className="flex items-center gap-1 font-mono text-xs">
          <input type="checkbox" aria-label={`${n} (${label})`} checked={checked.includes(n)} onChange={() => onToggle(n)} />
          {n}
        </label>
      ))}
    </div>
  );
}
