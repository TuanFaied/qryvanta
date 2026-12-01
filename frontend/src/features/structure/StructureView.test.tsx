import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { backend, type Finding, type QueryStructure, type StructureStatement } from "@/services/backend";
import type { AnalysisTarget } from "@/stores/analysis-store";
import { useCursorStore } from "@/stores/cursor-store";
import { StructureView } from "./StructureView";
import { joinStatement, spanOf, SQL, subqueryStatement } from "./structure-fixtures";
import { joinCounts } from "./structure-fixtures";

// The analyzed SQL starts on line 2 of the tab, after a comment.
const tabText = `-- report\n${SQL}`;
const start = tabText.indexOf(SQL);
const target: AnalysisTarget = { tabId: "t1", sql: SQL, tabText, startLine: 2, startColumn: 1, connectionId: "", database: "" };
const activeTab = { id: "t1", content: tabText };

const structure = (...statements: StructureStatement[]): QueryStructure =>
  ({ available: true, reason: "", syntaxErrors: 0, graph: { version: 1, order: "logical", statements } }) as QueryStructure;

const selected = () => [...document.querySelectorAll("[data-selected]")].map((el) => el.getAttribute("aria-label"));

afterEach(() => {
  vi.restoreAllMocks();
  useCursorStore.setState({ tabId: null, offset: 0 });
});

describe("StructureView", () => {
  it("selects a step's clause in the editor", async () => {
    vi.spyOn(backend, "queryStructure").mockResolvedValue(structure(joinStatement));
    const reveal = vi.fn();
    render(<StructureView target={target} findings={[]} activeTab={activeTab} onRevealRange={reveal} />);
    fireEvent.click(await screen.findByLabelText("LEFT JOIN, Join"));
    const join = spanOf("b ON b.id = a.id");
    expect(reveal).toHaveBeenCalledWith(2, join.column, join.length);
    expect(selected()).toEqual(["LEFT JOIN, Join"]);

    // The editor reports the cursor at the clause's start: the join stays selected, although the
    // table b starts there too.
    act(() => useCursorStore.getState().set("t1", start + join.offset));
    expect(selected()).toEqual(["LEFT JOIN, Join"]);
    expect(screen.getByText(/Logical clause order/)).toBeInTheDocument();
  });

  it("selects the step under the editor's cursor", async () => {
    vi.spyOn(backend, "queryStructure").mockResolvedValue(structure(joinStatement));
    render(<StructureView target={target} findings={[]} activeTab={activeTab} onRevealRange={vi.fn()} />);
    await screen.findByLabelText("WHERE, Filter");
    act(() => useCursorStore.getState().set("t1", start + spanOf("b.x").offset + 1));
    expect(selected()).toEqual(["WHERE, Filter"]);
    act(() => useCursorStore.getState().set("t1", start + spanOf("a ").offset));
    expect(selected()).toEqual(["a, Table or view"]);
    // Another tab's cursor, or a cursor before the analyzed text, selects nothing new.
    act(() => useCursorStore.getState().set("t2", start + spanOf("b.x").offset));
    act(() => useCursorStore.getState().set("t1", 2));
    expect(selected()).toEqual(["a, Table or view"]);
  });

  it("does not follow the cursor once the text changed", async () => {
    vi.spyOn(backend, "queryStructure").mockResolvedValue(structure(joinStatement));
    const reveal = vi.fn();
    render(<StructureView target={target} findings={[]} activeTab={{ id: "t1", content: `${tabText} -- edited` }} onRevealRange={reveal} />);
    fireEvent.click(await screen.findByLabelText("WHERE, Filter"));
    expect(reveal).not.toHaveBeenCalled();
    expect(screen.getByText(/text changed since it was analyzed/)).toBeInTheDocument();
  });

  it("badges findings on the steps they refer to", async () => {
    vi.spyOn(backend, "queryStructure").mockResolvedValue(structure(joinStatement));
    const cancelled = {
      ruleId: "QRY-JOIN-002",
      title: "LEFT JOIN cancelled",
      severity: "high",
      classification: "confirmed",
      span: spanOf("b.x = 1"),
      evidence: [],
      correction: { description: "", span: spanOf("b.id = a.id"), replacement: "" },
    } as unknown as Finding;
    render(<StructureView target={target} findings={[cancelled]} activeTab={activeTab} onRevealRange={vi.fn()} />);
    await screen.findByLabelText("WHERE, Filter");
    expect(screen.getAllByLabelText("1 finding: QRY-JOIN-002")).toHaveLength(2);
    expect(screen.getByLabelText("WHERE, Filter")).toContainElement(screen.getAllByLabelText("1 finding: QRY-JOIN-002")[1]!);
  });

  it("collapses a subquery", async () => {
    vi.spyOn(backend, "queryStructure").mockResolvedValue(structure(subqueryStatement));
    render(<StructureView target={target} findings={[]} activeTab={activeTab} onRevealRange={vi.fn()} />);
    await screen.findByLabelText("u, Table or view");
    expect(screen.getByText("correlated")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Collapse IN subquery" }));
    await waitFor(() => expect(screen.queryByLabelText("u, Table or view")).not.toBeInTheDocument());
    expect(screen.getByText("2 steps inside")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Expand IN subquery" }));
    expect(await screen.findByLabelText("u, Table or view")).toBeInTheDocument();
  });

  it("switches statements and reports an unavailable parser", async () => {
    const second = { ...joinStatement, kind: "delete", span: { offset: 0, length: 5, line: 3, column: 1 } } as StructureStatement;
    vi.spyOn(backend, "queryStructure").mockResolvedValueOnce(structure(joinStatement, second));
    const { rerender } = render(<StructureView target={target} findings={[]} activeTab={activeTab} onRevealRange={vi.fn()} />);
    const picker = await screen.findByRole("combobox", { name: "Statement" });
    expect([...picker.querySelectorAll("option")].map((o) => o.textContent)).toEqual(["1. SELECT (line 1)", "2. DELETE (line 3)"]);

    vi.spyOn(backend, "queryStructure").mockResolvedValueOnce({ ...structure(), available: false, reason: "sidecar not found" });
    rerender(<StructureView target={{ ...target, sql: "SELECT 2" }} findings={[]} activeTab={activeTab} onRevealRange={vi.fn()} />);
    expect(await screen.findByText(/unavailable: sidecar not found/)).toBeInTheDocument();
  });

  it("shows each step's rows with their source, and unavailable where nothing measured", async () => {
    vi.spyOn(backend, "queryStructure").mockResolvedValue(structure(joinStatement));
    const reveal = vi.fn();
    render(<StructureView target={target} findings={[]} activeTab={activeTab} onRevealRange={reveal} rowCounts={joinCounts} />);
    const source = await screen.findByLabelText("a, Table or view");
    expect(source).toHaveTextContent("12 rows · probe");
    expect(screen.getByText("12 rows · probe")).toHaveAttribute("title", "Probe p1: a has 12 rows (measured).");
    expect(screen.getByLabelText("LEFT JOIN, Join")).toHaveTextContent("9 rows · actual");
    expect(screen.getByLabelText("SELECT 1 column, Select list")).toHaveTextContent("~8.5 rows · estimate");
    expect(screen.getByText("~8.5 rows · estimate")).toHaveAttribute("data-count", "estimated");
    for (const label of ["b, Table or view", "WHERE, Filter"]) {
      expect(screen.getByLabelText(label)).toHaveTextContent("rows unavailable");
      expect(screen.getByLabelText(label)).not.toHaveTextContent(/\b0 rows/);
    }
    expect(screen.getByLabelText("Row count legend")).toHaveTextContent("never 0");

    // The change at the join links to the finding that explains it.
    const change = screen.getByRole("button", { name: "−3 a rows, explained by QRY-JOIN-005" });
    fireEvent.click(change);
    const on = spanOf("b.id = a.id");
    expect(reveal).toHaveBeenCalledWith(2, on.column, on.length);
    // Clicking the change does not select the join step.
    expect(selected()).toEqual([]);
  });

  it("shows no counts before the analysis has any", async () => {
    vi.spyOn(backend, "queryStructure").mockResolvedValue(structure(joinStatement));
    render(<StructureView target={target} findings={[]} activeTab={activeTab} onRevealRange={vi.fn()} />);
    await screen.findByLabelText("a, Table or view");
    expect(screen.queryByText(/rows unavailable|· probe/)).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Row count legend")).not.toBeInTheDocument();
  });
});
