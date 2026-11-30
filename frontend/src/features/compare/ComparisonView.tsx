import { useVirtualizer } from "@tanstack/react-virtual";
import { AlertTriangle, Copy, GitCompareArrows, X } from "lucide-react";
import { useMemo, useRef, useState, type RefObject } from "react";
import { EmptyState } from "@/components/shell/EmptyState";
import { Button } from "@/components/ui/button";
import { formatValue, isNull } from "@/features/execution/grid-format";
import { cn } from "@/lib/utils";
import type { AlignedRow, ComparisonResult, Value } from "@/services/backend";
import { useComparisonStore } from "@/stores/comparison-store";
import { copyText } from "@/utils/clipboard";
import { changeLabel, columnIndexes, countLabel, differencesTsv, rowValues, visibleRows, type ComparisonSide } from "./comparison-model";

export const COMPARE_ROW_HEIGHT = 24;
const STATUS_WIDTH = 112;
const CELL_WIDTH = 140;

const rowClass: Record<string, string> = {
  same: "",
  added: "bg-success/10",
  removed: "bg-destructive/10",
  changed: "bg-warning/10",
  duplicate: "bg-info/10",
};

const modeLabel: Record<string, string> = { key: "by key", columns: "selected columns", multiset: "full rows (multiset)" };

interface PaneProps {
  which: "left" | "right";
  side: ComparisonSide;
  result: ComparisonResult;
  rows: AlignedRow[];
  scrollRef: RefObject<HTMLDivElement | null>;
  onScroll: () => void;
}

/** One side of the comparison: a virtualized grid of the compared columns, aligned with the other. */
function Pane({ which, side, result, rows, scrollRef, onScroll }: PaneProps) {
  const indexes = useMemo(() => columnIndexes(result, side, which), [result, side, which]);
  const columns = result.columns ?? [];
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => COMPARE_ROW_HEIGHT,
    overscan: 12,
    initialRect: { width: 600, height: 400 },
  });
  const width = STATUS_WIDTH + columns.length * CELL_WIDTH;
  return (
    <div className="flex min-w-0 flex-1 flex-col border-r last:border-r-0">
      <div className="shrink-0 truncate border-b bg-panel px-2 py-1 text-[11px]">
        <span className="font-medium">{which === "left" ? "Left" : "Right"}:</span> {side.title} · {side.rows.length.toLocaleString("en-US")} rows
      </div>
      <div
        ref={scrollRef}
        role="grid"
        aria-label={`${which === "left" ? "Left" : "Right"} result`}
        aria-rowcount={rows.length + 1}
        onScroll={onScroll}
        className="relative min-h-0 flex-1 overflow-auto bg-editor font-mono text-xs"
      >
        <div style={{ width, minWidth: "100%" }}>
          <div role="row" className="sticky top-0 z-10 flex border-b bg-panel font-sans" style={{ height: COMPARE_ROW_HEIGHT }}>
            <div role="columnheader" className="flex shrink-0 items-center border-r px-2 text-muted-foreground" style={{ width: STATUS_WIDTH }}>
              Change
            </div>
            {columns.map((c) => (
              <div key={c.left} role="columnheader" className="flex shrink-0 items-center border-r px-2 font-medium" style={{ width: CELL_WIDTH }}>
                <span className="truncate">
                  {which === "left" ? c.left : c.right}
                  {c.key && <span className="ml-1 text-[10px] text-muted-foreground">key</span>}
                </span>
              </div>
            ))}
          </div>
          <div style={{ height: virtualizer.getTotalSize(), position: "relative" }}>
            {virtualizer.getVirtualItems().map((item) => {
              const a = rows[item.index]!;
              const index = which === "left" ? a.left : a.right;
              const values = rowValues(index, side, indexes);
              const count = countLabel(a);
              return (
                <div
                  key={item.key}
                  role="row"
                  data-kind={a.kind}
                  aria-label={`${changeLabel[a.kind]} row`}
                  className={cn("absolute left-0 flex border-b", values ? rowClass[a.kind] : "bg-muted/40")}
                  style={{ top: item.start, height: COMPARE_ROW_HEIGHT, width: "100%" }}
                >
                  <div className="flex shrink-0 items-center gap-1 border-r px-2 font-sans text-[11px]" style={{ width: STATUS_WIDTH }}>
                    {values ? (
                      <>
                        <span className={cn(a.kind === "same" && "text-muted-foreground")}>{changeLabel[a.kind]}</span>
                        {count && (
                          <span className="truncate text-[10px] text-muted-foreground" title={count}>
                            {count}
                          </span>
                        )}
                      </>
                    ) : (
                      <span className="text-muted-foreground italic">{a.kind === "added" ? "not on the left" : "not on the right"}</span>
                    )}
                  </div>
                  {values &&
                    values.map((v: Value, ci) => {
                      const changed = a.kind === "changed" && (a.changed ?? []).includes(ci);
                      return (
                        <div
                          key={ci}
                          role="gridcell"
                          data-changed={changed || undefined}
                          className={cn(
                            "flex shrink-0 items-center truncate border-r px-2",
                            changed && "bg-warning/30 font-semibold",
                            isNull(v) && "text-muted-foreground italic",
                          )}
                          style={{ width: CELL_WIDTH }}
                          title={formatValue(v)}
                        >
                          <span className="truncate">{formatValue(v)}</span>
                        </div>
                      );
                    })}
                </div>
              );
            })}
          </div>
        </div>
      </div>
    </div>
  );
}

interface ComparisonViewProps {
  left: ComparisonSide | null;
  right: ComparisonSide | null;
  result: ComparisonResult | null;
  error: string | null;
  running: boolean;
  onClose?: () => void;
}

/** The Comparison output tab: two results side by side, aligned, with their differences. */
export function ComparisonView({ left, right, result, error, running, onClose }: ComparisonViewProps) {
  const [onlyDifferences, setOnlyDifferences] = useState(false);
  const [copied, setCopied] = useState(false);
  const leftRef = useRef<HTMLDivElement>(null);
  const rightRef = useRef<HTMLDivElement>(null);
  const syncing = useRef(false);
  const rows = useMemo(() => (result ? visibleRows(result, onlyDifferences) : []), [result, onlyDifferences]);

  if (running) return <p className="p-4 text-xs text-muted-foreground">Comparing…</p>;
  if (error) {
    return (
      <div role="alert" className="m-3 rounded-md border border-destructive/40 bg-destructive/10 p-3 text-xs">
        The results cannot be compared: {error}
      </div>
    );
  }
  if (!result || !left || !right) {
    return (
      <EmptyState icon={GitCompareArrows} title="No comparison">
        Use “Compare with…” on a result to compare it with another tab’s result.
      </EmptyState>
    );
  }

  // Both panes scroll together, row for row.
  const sync = (from: RefObject<HTMLDivElement | null>, to: RefObject<HTMLDivElement | null>) => () => {
    if (syncing.current || !from.current || !to.current) {
      syncing.current = false;
      return;
    }
    if (to.current.scrollTop !== from.current.scrollTop) {
      syncing.current = true;
      to.current.scrollTop = from.current.scrollTop;
    }
  };

  const s = result.summary;
  const keyNames = (result.columns ?? []).filter((c) => c.key).map((c) => c.left);
  const counts: [string, number, string][] =
    result.mode === "key"
      ? [
          ["same", s.same, ""],
          ["changed", s.changed, "text-warning"],
          ["added", s.added, "text-success"],
          ["removed", s.removed, "text-destructive"],
          ["duplicate keys", s.duplicateKeys, "text-info"],
        ]
      : [
          ["same", s.same, ""],
          ["more on the right", s.added, "text-success"],
          ["more on the left", s.removed, "text-destructive"],
        ];

  return (
    <div className="flex h-full flex-col">
      <div className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1 border-b px-3 py-1.5 text-xs">
        <span className="font-medium" aria-label="Verdict">
          {verdict(result)}
        </span>
        <span className="text-muted-foreground">
          Compared {modeLabel[result.mode] ?? result.mode}
          {keyNames.length > 0 && ` on ${keyNames.join(", ")}`}
        </span>
        <span aria-label="Summary" className="flex flex-wrap gap-2">
          {counts.map(([label, n, cls]) => (
            <span key={label} className={cn(n > 0 && cls)}>
              {n.toLocaleString("en-US")} {label}
            </span>
          ))}
        </span>
        <div className="ml-auto flex items-center gap-2">
          <label className="flex items-center gap-1">
            <input type="checkbox" checked={onlyDifferences} onChange={(e) => setOnlyDifferences(e.target.checked)} />
            Only differences
          </label>
          <Button
            size="sm"
            variant="ghost"
            className="h-6 gap-1 px-2 text-xs"
            onClick={() => {
              void copyText(differencesTsv(result, left, right)).then((ok) => setCopied(ok));
            }}
          >
            <Copy className="size-3.5" />
            {copied ? "Copied" : "Copy differences"}
          </Button>
          {onClose && (
            <Button size="sm" variant="ghost" className="h-6 px-1.5" aria-label="Close the comparison" onClick={onClose}>
              <X className="size-3.5" />
            </Button>
          )}
        </div>
      </div>
      {(result.incomplete ?? []).length > 0 && (
        <div role="alert" className="flex shrink-0 items-start gap-2 border-b border-warning/40 bg-warning/10 px-3 py-1.5 text-xs">
          <AlertTriangle className="mt-0.5 size-3.5 shrink-0 text-warning" />
          <div>
            The comparison is incomplete.
            {(result.incomplete ?? []).map((m) => (
              <div key={m}>{m}</div>
            ))}
          </div>
        </div>
      )}
      {((result.onlyLeft ?? []).length > 0 || (result.onlyRight ?? []).length > 0 || (result.notes ?? []).length > 0) && (
        <div className="shrink-0 space-y-0.5 border-b px-3 py-1 text-[11px] text-muted-foreground">
          {(result.onlyLeft ?? []).length > 0 && <div>Only in the left result (not compared): {result.onlyLeft!.join(", ")}</div>}
          {(result.onlyRight ?? []).length > 0 && <div>Only in the right result (not compared): {result.onlyRight!.join(", ")}</div>}
          {(result.notes ?? []).map((n) => (
            <div key={n}>{n}</div>
          ))}
        </div>
      )}
      {rows.length === 0 ? (
        <EmptyState icon={GitCompareArrows} title={onlyDifferences ? "No differences" : "No rows"}>
          {onlyDifferences ? "Every compared row is the same on both sides." : "Neither result has rows."}
        </EmptyState>
      ) : (
        <div className="flex min-h-0 flex-1">
          <Pane which="left" side={left} result={result} rows={rows} scrollRef={leftRef} onScroll={sync(leftRef, rightRef)} />
          <Pane which="right" side={right} result={result} rows={rows} scrollRef={rightRef} onScroll={sync(rightRef, leftRef)} />
        </div>
      )}
    </div>
  );
}

function verdict(r: ComparisonResult): string {
  if (r.equal) return "The results are equal.";
  const s = r.summary;
  const differs = s.added + s.removed + s.changed + s.duplicateKeys > 0 || (r.onlyLeft ?? []).length + (r.onlyRight ?? []).length > 0;
  if (!differs && !r.complete) return "No difference found, but the comparison is incomplete.";
  return "The results differ.";
}

/** The Comparison tab bound to the comparison store. */
export function ComparisonPanel() {
  const { left, right, result, error, running, clear } = useComparisonStore();
  return <ComparisonView left={left} right={right} result={result} error={error} running={running} onClose={left ? clear : undefined} />;
}
