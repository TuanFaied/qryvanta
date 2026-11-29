import { create } from "zustand";

/** Where the editor's cursor (the start of its selection) is, as a UTF-16 offset into a tab's text. */
interface CursorState {
  tabId: string | null;
  offset: number;
  set: (tabId: string, offset: number) => void;
}

export const useCursorStore = create<CursorState>((set) => ({
  tabId: null,
  offset: 0,
  set: (tabId, offset) => set({ tabId, offset }),
}));
