import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { backend, type HistoryStatus } from "@/services/backend";
import { useHistoryStore } from "@/stores/history-store";
import { testConfig, testInfo } from "@/test/fixtures";
import { SettingsDialog } from "./SettingsDialog";

const historyStatus = (extra: Partial<HistoryStatus> = {}): HistoryStatus => ({
  enabled: true,
  available: true,
  path: "C:\\Users\\me\\AppData\\Roaming\\Qryvanta\\history.db",
  reason: "",
  canMoveAside: false,
  sessions: 12,
  runs: 40,
  ...extra,
});

// The History section reads the history status; there is no backend in tests.
beforeEach(() => {
  useHistoryStore.setState({ status: null, message: null, busy: false });
  vi.spyOn(backend, "historyStatus").mockResolvedValue(historyStatus());
});
afterEach(() => vi.restoreAllMocks());

function setup(onSave = vi.fn()) {
  const onOpenChange = vi.fn();
  render(
    <SettingsDialog
      open
      onOpenChange={onOpenChange}
      config={testConfig()}
      info={testInfo()}
      onSave={onSave}
      onLoadDefaults={vi.fn().mockResolvedValue(testConfig())}
      onOpenLogFolder={vi.fn().mockResolvedValue(undefined)}
    />,
  );
  return { onSave, onOpenChange, user: userEvent.setup() };
}

describe("SettingsDialog", () => {
  it("shows the version, commit and build in About", () => {
    setup();
    const about = screen.getByLabelText("About Qryvanta");
    expect(about).toHaveTextContent("Version0.1.0-test");
    expect(about).toHaveTextContent("Commitabc123");
    expect(about).toHaveTextContent("Built withgo1.26, windows/amd64");
  });

  it("saves edited values and closes", async () => {
    const onSave = vi.fn().mockImplementation(async (config) => ({ ok: true, config, fieldErrors: {} }));
    const { user, onOpenChange } = setup(onSave);

    const maxRows = screen.getByLabelText("Maximum rows");
    await user.clear(maxRows);
    await user.type(maxRows, "500");
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(onSave).toHaveBeenCalledOnce();
    expect(onSave.mock.calls[0]![0].execution.maxRows).toBe(500);
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("shows backend field errors and stays open", async () => {
    const onSave = vi.fn().mockImplementation(async (config) => ({
      ok: false,
      config,
      fieldErrors: { "execution.timeoutSeconds": "must be between 1 and 3600" },
    }));
    const { user, onOpenChange } = setup(onSave);

    const timeout = screen.getByLabelText("Query timeout");
    await user.clear(timeout);
    await user.type(timeout, "0");
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("Query timeout must be between 1 and 3600")).toBeInTheDocument();
    expect(onOpenChange).not.toHaveBeenCalledWith(false);
  });

  it("rejects non-numeric input without calling the backend", async () => {
    const { user, onSave } = setup();
    const timeout = screen.getByLabelText("Query timeout");
    await user.clear(timeout);
    await user.type(timeout, "abc");
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(screen.getByText("Query timeout must be a whole number")).toBeInTheDocument();
    expect(onSave).not.toHaveBeenCalled();
  });

  it("asks for confirmation before turning read-only mode off", async () => {
    const { user, onSave } = setup(vi.fn().mockImplementation(async (config) => ({ ok: true, config, fieldErrors: {} })));
    await user.click(screen.getByLabelText("Read-only mode"));
    expect(await screen.findByRole("alertdialog", { name: /Allow queries that modify data/ })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Keep read-only mode" }));
    expect(screen.getByLabelText("Read-only mode")).toBeChecked();
    expect(screen.queryByText(/modify data will be allowed/)).not.toBeInTheDocument();

    await user.click(screen.getByLabelText("Read-only mode"));
    await user.click(await screen.findByRole("button", { name: "Allow modifications" }));
    expect(screen.getByLabelText("Read-only mode")).not.toBeChecked();
    expect(screen.getByText(/modify data will be allowed/)).toBeInTheDocument();
    // The lock wait limit only applies in read-only mode, so it is hidden now.
    expect(screen.queryByLabelText("Lock wait limit (read-only mode)")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(onSave.mock.calls[0]![0].execution.readOnly).toBe(false);
  });

  it("turns read-only mode back on without confirmation and shows the lock wait limit", async () => {
    const { user } = setup();
    expect(screen.getByLabelText("Lock wait limit (read-only mode)")).toHaveValue("5");
    await user.click(screen.getByLabelText("Read-only mode"));
    await user.click(await screen.findByRole("button", { name: "Allow modifications" }));
    await user.click(screen.getByLabelText("Read-only mode"));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(screen.getByLabelText("Read-only mode")).toBeChecked();
  });

  it("shows the history file, and clears history after a confirmation", async () => {
    const clear = vi.spyOn(backend, "clearHistory").mockResolvedValue({ error: "", movedTo: "", status: historyStatus({ sessions: 0, runs: 0 }) });
    const { user } = setup();
    expect(await screen.findByText("12 sessions, 40 runs.")).toBeInTheDocument();
    expect(screen.getByLabelText("History file")).toHaveTextContent("history.db");
    await user.click(screen.getByRole("button", { name: "Clear history…" }));
    expect(screen.getByText(/permanently deletes 12 sessions and 40 runs/)).toBeInTheDocument();
    expect(clear).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Clear history" }));
    await waitFor(() => expect(clear).toHaveBeenCalled());
    expect(await screen.findByText("0 sessions, 0 runs.")).toBeInTheDocument();
  });

  it("explains a damaged history file and moves it aside on request", async () => {
    vi.spyOn(backend, "historyStatus").mockResolvedValue(
      historyStatus({ available: false, canMoveAside: true, reason: "The history file is damaged.", sessions: 0, runs: 0 }),
    );
    const move = vi.spyOn(backend, "moveHistoryAside").mockResolvedValue({
      error: "",
      movedTo: "history.db.broken-20261201T093000",
      status: historyStatus({ sessions: 0, runs: 0 }),
    });
    const { user } = setup();
    expect(await screen.findByRole("alert")).toHaveTextContent("History is off: The history file is damaged.");
    expect(screen.queryByRole("button", { name: "Clear history…" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /Move the file aside/ }));
    await waitFor(() => expect(move).toHaveBeenCalled());
    expect(await screen.findByText(/old history file was kept as history.db.broken-20261201T093000/)).toBeInTheDocument();
  });

  it("offers the SQL text switch and the sample size only with samples on", async () => {
    const onSave = vi.fn().mockImplementation(async (config) => ({ ok: true, config, fieldErrors: {} }));
    const { user } = setup(onSave);
    expect(screen.queryByLabelText("Result sample size")).not.toBeInTheDocument();
    await user.click(screen.getByRole("switch", { name: /Store SQL text/ }));
    await user.click(screen.getByRole("switch", { name: /Store result samples/ }));
    expect(screen.getByLabelText("Result sample size")).toHaveValue("50");
    const max = screen.getByLabelText("Keep at most");
    await user.clear(max);
    await user.type(max, "100");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(onSave).toHaveBeenCalled());
    const saved = onSave.mock.calls[0]![0];
    expect(saved.history).toEqual({ enabled: true, retentionDays: 30, maxSessions: 100, storeSqlText: false, storeResultSamples: true, resultSampleRows: 50 });
  });
});
