import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { backend, Outcome } from "@/services/backend";
import { useComparisonStore } from "@/stores/comparison-store";
import type { EditorTab } from "@/stores/editor-store";
import { useExecutionStore, type Run } from "@/stores/execution-store";
import { CompareDialog } from "./CompareDialog";
import { keyResult, left, right } from "./compare-fixtures";

const tab = (id: string, title: string, content = "SELECT 1"): EditorTab =>
  ({ id, title, content, savedContent: content, path: null, encoding: "", connectionId: "c1", database: "Sales" }) as EditorTab;

const run = (tabId: string, side: typeof left, outcome = Outcome.OutcomeSucceeded): Run =>
  ({
    runId: `r-${tabId}`,
    tabId,
    connectionId: "c1",
    database: "Sales",
    status: "finished",
    startedAt: 0,
    finishedAt: 1,
    lineOffset: 0,
    batches: [],
    resultSets: [{ index: 0, batch: 0, columns: side.columns, rows: side.rows }],
    messages: [],
    plan: "",
    plans: [],
    summary: { outcome } as Run["summary"],
    error: null,
  }) as Run;

const buggy = tab("t1", "Buggy");
const correct = tab("t2", "Correct");

beforeEach(() => {
  useExecutionStore.setState({ runs: { t1: run("t1", left), t2: run("t2", right) } });
  useComparisonStore.getState().clear();
});
afterEach(() => vi.restoreAllMocks());

const renderDialog = (props: Partial<Parameters<typeof CompareDialog>[0]> = {}) => {
  const onCompared = vi.fn();
  render(
    <CompareDialog
      open
      onOpenChange={() => {}}
      leftTab={buggy}
      tabs={[buggy, correct]}
      activeConnectionId="c1"
      readOnly
      onCompared={onCompared}
      {...props}
    />,
  );
  return onCompared;
};

describe("CompareDialog", () => {
  it("suggests key columns from metadata, which the user confirms by comparing", async () => {
    const suggest = vi.spyOn(backend, "suggestCompareKeys").mockResolvedValue(["EmployeeID"]);
    const compare = vi.spyOn(backend, "compareResults").mockResolvedValue({ error: "", result: keyResult });
    const onCompared = renderDialog();
    expect(screen.getByRole("combobox", { name: "Compare with" })).toHaveTextContent("Correct — latest result: 3 rows");
    fireEvent.click(screen.getByLabelText(/By key/));
    await waitFor(() => expect(screen.getByLabelText("EmployeeID (key)")).toBeChecked());
    expect(screen.getByText(/Suggested: EmployeeID, a key of a table both queries read/)).toBeInTheDocument();
    expect(suggest).toHaveBeenCalledWith("c1", "Sales", "SELECT 1", "SELECT 1", ["EmployeeID", "Name", "Department"], ["EmployeeID", "Name", "Department"]);

    fireEvent.click(screen.getByRole("button", { name: "Compare" }));
    await waitFor(() => expect(onCompared).toHaveBeenCalled());
    const [l, r, options] = compare.mock.calls[0]!;
    expect(l.rows).toHaveLength(2);
    expect(r.rows).toHaveLength(3);
    expect(options).toEqual({ keys: ["EmployeeID"], columns: [], mapping: {}, caseInsensitive: false });
    expect(useComparisonStore.getState().result).toBe(keyResult);
    expect(useComparisonStore.getState().left?.title).toBe("Buggy");
  });

  it("needs key columns in key mode, and maps columns whose names differ", async () => {
    vi.spyOn(backend, "suggestCompareKeys").mockResolvedValue([]);
    const compare = vi.spyOn(backend, "compareResults").mockResolvedValue({ error: "", result: keyResult });
    const renamed = { ...right, columns: [right.columns[0]!, { ...right.columns[1]!, name: "FullName" }, right.columns[2]!] };
    useExecutionStore.setState({ runs: { t1: run("t1", left), t2: run("t2", renamed, Outcome.OutcomeTruncated) } });
    renderDialog();
    fireEvent.click(screen.getByLabelText(/By key/));
    expect(screen.getByRole("button", { name: "Compare" })).toBeDisabled();
    fireEvent.click(screen.getByLabelText("EmployeeID (key)"));
    fireEvent.change(screen.getByRole("combobox", { name: "Right column for Name" }), { target: { value: "FullName" } });
    fireEvent.click(screen.getByLabelText(/ignoring case/));
    fireEvent.click(screen.getByRole("button", { name: "Compare" }));
    await waitFor(() => expect(compare).toHaveBeenCalled());
    const [, r, options] = compare.mock.calls[0]!;
    expect(r.truncated).toBe(true);
    expect(options).toEqual({ keys: ["EmployeeID"], columns: [], mapping: { Name: "FullName" }, caseInsensitive: true });
  });

  it("runs a tab without a result only in read-only mode", () => {
    vi.spyOn(backend, "suggestCompareKeys").mockResolvedValue([]);
    useExecutionStore.setState({ runs: { t1: run("t1", left) } });
    renderDialog({ readOnly: false });
    expect(screen.getByRole("combobox", { name: "Compare with" })).toHaveTextContent("Correct — no result yet");
    expect(screen.getByText(/Running from here needs read-only mode/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Run and compare" })).toBeDisabled();
  });

  it("says when there is no other tab", () => {
    renderDialog({ tabs: [buggy] });
    expect(screen.getByText("Open another query tab to compare with.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Compare" })).toBeDisabled();
  });
});
