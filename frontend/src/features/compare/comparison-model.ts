import type { AlignedRow, ComparisonResult, ResultColumn, Value } from "@/services/backend";
import { formatValue } from "@/features/execution/grid-format";

/**
 * Pure helpers for the comparison viewer: which aligned rows to show, where each compared column
 * is in a side's rows, and the differences as TSV. The comparison itself is the backend's
 * (internal/compare, architecture D6a).
 */

/** One compared result: a tab's latest run (its first result set). */
export interface ComparisonSide {
  tabId: string;
  /** The run the result came from: the comparison is recorded with the left run's session. */
  runId?: string;
  /** The tab's title when compared. */
  title: string;
  columns: ResultColumn[];
  rows: Value[][];
  /** A row or size limit stopped the run: the comparison is incomplete. */
  truncated: boolean;
}

/** The aligned rows to show: all of them, or only the differences. */
export function visibleRows(result: ComparisonResult, onlyDifferences: boolean): AlignedRow[] {
  const all = result.aligned ?? [];
  return onlyDifferences ? all.filter((a) => a.kind !== "same") : all;
}

/** Where each compared column is in a side's rows (by name, ignoring case). */
export function columnIndexes(result: ComparisonResult, side: ComparisonSide, which: "left" | "right"): number[] {
  return (result.columns ?? []).map((c) => {
    const name = (which === "left" ? c.left : c.right).toLowerCase();
    return side.columns.findIndex((col) => col.name.toLowerCase() === name);
  });
}

/** The values a side shows for an aligned row, or null when the row has no counterpart there. */
export function rowValues(row: number, side: ComparisonSide, indexes: number[]): Value[] | null {
  if (row < 0) return null;
  const values = side.rows[row];
  if (!values) return null;
  return indexes.map((i) => (i >= 0 ? (values[i] ?? null) : null));
}

export const changeLabel: Record<string, string> = {
  same: "Same",
  added: "Added",
  removed: "Removed",
  changed: "Changed",
  duplicate: "Duplicate key",
};

/** "3× left, 1× right" for multiset rows whose counts differ. */
export function countLabel(a: AlignedRow): string | null {
  if (!a.leftCount && !a.rightCount) return null;
  return `${a.leftCount ?? 0}× left, ${a.rightCount ?? 0}× right`;
}

function tsvField(text: string): string {
  return /[\t\n\r"]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text;
}

/**
 * The differences as TSV, for pasting into a spreadsheet: one line per side of each difference
 * (a changed row has a left and a right line), with the change, the side and the compared
 * columns, and the duplicate counts in multiset modes.
 */
export function differencesTsv(result: ComparisonResult, left: ComparisonSide, right: ComparisonSide): string {
  const li = columnIndexes(result, left, "left");
  const ri = columnIndexes(result, right, "right");
  const header = ["Change", "Side", ...(result.columns ?? []).map((c) => c.left), "Count"];
  const lines = [header.map(tsvField).join("\t")];
  const line = (a: AlignedRow, side: "left" | "right") => {
    const values = side === "left" ? rowValues(a.left, left, li) : rowValues(a.right, right, ri);
    if (!values) return;
    const cells = [changeLabel[a.kind] ?? a.kind, side, ...values.map((v) => (v == null ? "NULL" : formatValue(v))), countLabel(a) ?? ""];
    lines.push(cells.map(tsvField).join("\t"));
  };
  for (const a of visibleRows(result, true)) {
    line(a, "left");
    line(a, "right");
  }
  return lines.join("\n") + "\n";
}
