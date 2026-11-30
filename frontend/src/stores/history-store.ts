import { create } from "zustand";
import { backend, type HistoryStatus } from "@/services/backend";

/** The local history database's status, for the status bar and Settings. */
interface HistoryState {
  status: HistoryStatus | null;
  /** The last action's error, or where Move aside put the old file. */
  message: string | null;
  busy: boolean;
  refresh: () => Promise<void>;
  clear: () => Promise<void>;
  moveAside: () => Promise<void>;
}

export const useHistoryStore = create<HistoryState>((set) => ({
  status: null,
  message: null,
  busy: false,

  refresh: async () => {
    try {
      set({ status: await backend.historyStatus() });
    } catch {
      // The status bar shows nothing rather than a guess.
    }
  },

  clear: async () => {
    set({ busy: true, message: null });
    try {
      const r = await backend.clearHistory();
      set({ status: r.status, message: r.error || "History cleared." });
    } catch (err) {
      set({ message: err instanceof Error ? err.message : String(err) });
    } finally {
      set({ busy: false });
    }
  },

  moveAside: async () => {
    set({ busy: true, message: null });
    try {
      const r = await backend.moveHistoryAside();
      set({ status: r.status, message: r.error || `The old history file was kept as ${r.movedTo}.` });
    } catch (err) {
      set({ message: err instanceof Error ? err.message : String(err) });
    } finally {
      set({ busy: false });
    }
  },
}));
