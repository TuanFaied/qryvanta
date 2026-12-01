import { fireEvent, render as rtlRender, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ReactElement } from "react";
import { TooltipProvider } from "@/components/ui/tooltip";
import { backend, type HistoryFilter, type RecordedSession, type SessionRecord } from "@/services/backend";
import { HistoryPanel } from "./HistoryPanel";

const record = (id: string, extra: Partial<SessionRecord> = {}): SessionRecord =>
  ({
    id,
    kind: "run",
    title: "",
    note: "",
    startedAt: "2026-12-01T09:00:00Z",
    updatedAt: "2026-12-01T09:00:01Z",
    connectionId: "c1",
    connectionName: "Fixture",
    database: "Sales",
    sql: `SELECT * FROM dbo.${id}`,
    hasSql: true,
    findings: 0,
    runs: 1,
    outcome: "succeeded",
    rows: 3,
    elapsedMs: 12,
    ...extra,
  }) as SessionRecord;

const debugDetail = (): RecordedSession =>
  ({
    session: record("Employees", { kind: "debug", findings: 1 }),
    runs: [
      {
        id: "r1",
        startedAt: "2026-12-01T09:00:00Z",
        finishedAt: "2026-12-01T09:00:01Z",
        connectionId: "c1",
        connectionName: "Fixture",
        database: "Sales",
        sql: "SELECT * FROM dbo.Employees",
        hasSql: true,
        policy: { readOnly: true, timeoutSeconds: 30, maxRows: 10000, maxResultBytes: 1 },
        outcome: "succeeded",
        error: "",
        elapsedMs: 12,
        rows: 9,
        resultSets: [{ batch: 0, columns: ["EmployeeID", "Name"], rows: 9 }],
        messages: [{ kind: "info", text: "(9 rows affected)" }],
        plans: [],
        samples: [],
      },
    ],
    diagnosis: {
      statements: 1,
      syntaxErrors: 0,
      findings: [
        {
          ruleId: "QRY-JOIN-005",
          title: "INNER JOIN drops dbo.Employees rows where DepartmentID is NULL",
          explanation: "Use a LEFT JOIN.",
          severity: "medium",
          classification: "confirmed",
          span: { offset: 0, length: 6, line: 1, column: 1 },
          evidence: [{ kind: "probe", summary: "3 of 12 rows have no match (measured).", probe: { sql: "", result: "3" } }],
        },
      ],
      dismissed: [],
      probes: [],
      results: [{ probeId: "p1", elapsedMs: 3, error: "", summary: "3 of 12 rows have no match (measured).", showsProblem: true, values: {} }],
      steps: [],
      plans: [],
    },
    structure: null,
  }) as unknown as RecordedSession;

const render = (ui: ReactElement) => rtlRender(<TooltipProvider>{ui}</TooltipProvider>);

afterEach(() => vi.restoreAllMocks());

describe("HistoryPanel", () => {
  it("lists sessions and searches by SQL text, connection, outcome and date", async () => {
    const list = vi.spyOn(backend, "historyList").mockImplementation(async (f: HistoryFilter) => ({
      error: "",
      sessions: f.text ? [record("Orders")] : [record("Orders"), record("Customers", { kind: "debug", findings: 2, outcome: "failed" })],
    }));
    render(<HistoryPanel onRerun={vi.fn()} />);
    const items = await screen.findAllByRole("button", { name: /^Open / });
    expect(items).toHaveLength(2);
    expect(screen.getByText("2 findings")).toBeInTheDocument();
    expect(screen.getByLabelText("Debugging session")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("Search SQL text"), { target: { value: "orders" } });
    fireEvent.change(screen.getByLabelText("Connection"), { target: { value: "fix" } });
    fireEvent.change(screen.getByLabelText("Outcome"), { target: { value: "failed" } });
    fireEvent.change(screen.getByLabelText("From"), { target: { value: "2026-12-01" } });
    await waitFor(() => expect(screen.getAllByRole("button", { name: /^Open / })).toHaveLength(1));
    const last = list.mock.calls.at(-1)![0];
    expect(last).toMatchObject({ text: "orders", connection: "fix", outcome: "failed", from: "2026-12-01" });
  });

  it("explains an empty history when it is unavailable", async () => {
    vi.spyOn(backend, "historyList").mockResolvedValue({ error: "History is turned off (Settings > History).", sessions: [] });
    render(<HistoryPanel onRerun={vi.fn()} />);
    expect(await screen.findByRole("alert")).toHaveTextContent("History is turned off (Settings > History). Queries still run as usual.");
  });

  it("opens a session read-only, as recorded", async () => {
    vi.spyOn(backend, "historyList").mockResolvedValue({ error: "", sessions: [record("Employees", { kind: "debug", findings: 1 })] });
    const get = vi.spyOn(backend, "historySession").mockResolvedValue({ error: "", detail: debugDetail() });
    const note = vi.spyOn(backend, "setHistoryNote").mockResolvedValue("");
    const user = userEvent.setup();
    render(<HistoryPanel onRerun={vi.fn()} />);
    await user.click(await screen.findByRole("button", { name: "Open SELECT * FROM dbo.Employees" }));
    expect(get).toHaveBeenCalledWith("Employees");
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/nothing is recomputed/)).toBeInTheDocument();
    expect(within(dialog).getByLabelText("SQL")).toHaveTextContent("SELECT * FROM dbo.Employees");
    expect(within(dialog).getByLabelText("Run 1")).toHaveTextContent("succeeded · 9 rows");
    expect(within(dialog).getByLabelText("Run 1")).toHaveTextContent("read-only mode");
    expect(within(dialog).getByText("(9 rows affected)")).toBeInTheDocument();

    await user.click(within(dialog).getByRole("tab", { name: "Findings (1)" }));
    expect(within(dialog).getByLabelText("Recorded findings")).toHaveTextContent("QRY-JOIN-005");
    expect(within(dialog).getByLabelText("Recorded findings")).toHaveTextContent("3 of 12 rows have no match (measured).");
    expect(within(dialog).getByLabelText("Probe results")).toHaveTextContent("p1: 3 of 12 rows have no match");

    await user.click(within(dialog).getByRole("tab", { name: "Overview" }));
    await user.type(within(dialog).getByLabelText("Title"), "Missing employees");
    await user.click(within(dialog).getByRole("button", { name: "Save title and note" }));
    await waitFor(() => expect(note).toHaveBeenCalledWith("Employees", "Missing employees", ""));
    expect(await within(dialog).findByText("Saved.")).toBeInTheDocument();
  });

  it("exports a session as a report in the chosen format", async () => {
    vi.spyOn(backend, "historyList").mockResolvedValue({ error: "", sessions: [record("Employees", { kind: "debug", findings: 1 })] });
    const detail = {
      ...debugDetail(),
      connection: {
        server: { name: "SQLDEV01", productVersion: "16.0.4135.4", productLevel: "RTM", edition: "Developer Edition (64-bit)", engineEdition: 3, cloud: false },
        access: { database: "Sales", level: "read_only", reasons: [], error: "" },
      },
      comparisons: [
        {
          left: { runId: "r1", title: "Buggy", rows: 9, truncated: false },
          right: { runId: "r2", title: "Fixed", rows: 12, truncated: false },
          result: { equal: false, summary: { added: 3, removed: 0, changed: 0 } },
        },
      ],
    } as unknown as RecordedSession;
    vi.spyOn(backend, "historySession").mockResolvedValue({ error: "", detail });
    const exportReport = vi
      .spyOn(backend, "exportHistoryReport")
      .mockResolvedValueOnce({ cancelled: false, path: "D:/reports/employees.md", error: "" })
      .mockResolvedValueOnce({ cancelled: true, path: "", error: "" })
      .mockResolvedValueOnce({ cancelled: false, path: "", error: "Could not save x.html: disk full" });
    const user = userEvent.setup();
    render(<HistoryPanel onRerun={vi.fn()} />);
    await user.click(await screen.findByRole("button", { name: "Open SELECT * FROM dbo.Employees" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByLabelText("Server")).toHaveTextContent("SQLDEV01 · Developer Edition (64-bit) 16.0.4135.4 · write access: read-only");
    expect(within(dialog).getByText(/1 comparison recorded: Buggy vs Fixed \(3 added, 0 removed, 0 changed\)/)).toBeInTheDocument();

    const exportAs = async (label: string) => {
      await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: /Export report/ }));
      await user.click(await screen.findByRole("menuitem", { name: new RegExp(label) }));
    };
    await exportAs("Markdown");
    await waitFor(() => expect(exportReport).toHaveBeenCalledWith("Employees", "md"));
    expect(await screen.findByRole("status")).toHaveTextContent("Report saved to D:/reports/employees.md");

    await exportAs("JSON");
    await waitFor(() => expect(exportReport).toHaveBeenLastCalledWith("Employees", "json"));
    await waitFor(() => expect(screen.queryByRole("status")).not.toBeInTheDocument());

    await exportAs("HTML");
    await waitFor(() => expect(exportReport).toHaveBeenLastCalledWith("Employees", "html"));
    expect(await within(screen.getByRole("dialog")).findByRole("alert")).toHaveTextContent("disk full");
  });

  it("reruns a session's SQL", async () => {
    vi.spyOn(backend, "historyList").mockResolvedValue({ error: "", sessions: [record("Orders"), record("Hidden", { hasSql: false, sql: "" })] });
    const onRerun = vi.fn();
    render(<HistoryPanel onRerun={onRerun} />);
    fireEvent.click(await screen.findByRole("button", { name: "Rerun SELECT * FROM dbo.Orders in a new tab" }));
    expect(onRerun).toHaveBeenCalledWith(expect.objectContaining({ id: "Orders", sql: "SELECT * FROM dbo.Orders" }));
    // A session stored without its SQL cannot be rerun.
    expect(screen.queryByRole("button", { name: /Rerun \(SQL not stored\)/ })).not.toBeInTheDocument();
  });

  it("deletes a session after a confirmation", async () => {
    const list = vi
      .spyOn(backend, "historyList")
      .mockResolvedValueOnce({ error: "", sessions: [record("Orders")] })
      .mockResolvedValue({ error: "", sessions: [] });
    const del = vi.spyOn(backend, "deleteHistorySession").mockResolvedValue("");
    const user = userEvent.setup();
    render(<HistoryPanel onRerun={vi.fn()} />);
    await user.click(await screen.findByRole("button", { name: "Delete SELECT * FROM dbo.Orders" }));
    expect(del).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(del).toHaveBeenCalledWith("Orders"));
    await waitFor(() => expect(list.mock.calls.length).toBeGreaterThanOrEqual(2));
    expect(await screen.findByText("No sessions")).toBeInTheDocument();
  });
});
