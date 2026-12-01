import { create } from "zustand";
import { backend, type CompareOptions, type ComparisonResult } from "@/services/backend";
import type { ComparisonSide } from "@/features/compare/comparison-model";

/** The comparison shown in the Comparison output tab. Its rows are the runs' rows, in memory only. */
interface ComparisonState {
  left: ComparisonSide | null;
  right: ComparisonSide | null;
  options: CompareOptions | null;
  result: ComparisonResult | null;
  /** The columns cannot be compared (missing, incompatible types), or the backend failed. */
  error: string | null;
  running: boolean;
  /** Compares two results; a newer comparison replaces the older one. */
  compare: (left: ComparisonSide, right: ComparisonSide, options: CompareOptions) => Promise<boolean>;
  clear: () => void;
}

let counter = 0;

export const useComparisonStore = create<ComparisonState>((set) => ({
  left: null,
  right: null,
  options: null,
  result: null,
  error: null,
  running: false,

  compare: async (left, right, options) => {
    const id = ++counter;
    set({ left, right, options, result: null, error: null, running: true });
    try {
      const c = await backend.compareResults(
        { columns: left.columns, rows: left.rows, truncated: left.truncated, runId: left.runId, title: left.title },
        { columns: right.columns, rows: right.rows, truncated: right.truncated, runId: right.runId, title: right.title },
        options,
      );
      if (id !== counter) return false;
      set({ running: false, result: c.error ? null : c.result, error: c.error || null });
      return !c.error;
    } catch (err) {
      if (id !== counter) return false;
      set({ running: false, error: err instanceof Error ? err.message : String(err) });
      return false;
    }
  },

  clear: () => {
    counter++;
    set({ left: null, right: null, options: null, result: null, error: null, running: false });
  },
}));
