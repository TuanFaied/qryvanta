import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi, type MockInstance } from "vitest";
import { PanelErrorBoundary } from "./PanelErrorBoundary";

let failing = true;
function Fragile() {
  if (failing) throw new Error("Cannot read properties of undefined (reading 'rows')\n    at ResultGrid (ResultGrid.tsx:12:3)");
  return <p>Results are back</p>;
}

describe("PanelErrorBoundary", () => {
  let consoleError: MockInstance;
  beforeEach(() => {
    failing = true;
    consoleError = vi.spyOn(console, "error").mockImplementation(() => undefined);
  });
  afterEach(() => consoleError.mockRestore());

  it("keeps a crash inside its panel, without the stack, and reloads the panel", async () => {
    render(
      <div>
        <PanelErrorBoundary name="The output panel">
          <Fragile />
        </PanelErrorBoundary>
        <PanelErrorBoundary name="The editor">
          <p>Editor still here</p>
        </PanelErrorBoundary>
      </div>,
    );
    const alert = screen.getByRole("alert");
    expect(alert).toHaveTextContent("The output panel stopped working");
    expect(alert).toHaveTextContent("Cannot read properties of undefined (reading 'rows'). The rest of Qryvanta is not affected.");
    expect(alert).not.toHaveTextContent("ResultGrid.tsx");
    expect(screen.getByText("Editor still here")).toBeInTheDocument();
    // The details go to the developer console.
    expect(consoleError).toHaveBeenCalledWith("The output panel stopped working", expect.any(Error), expect.anything());

    failing = false;
    await userEvent.click(screen.getByRole("button", { name: "Reload panel" }));
    expect(screen.getByText("Results are back")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("floats over the window for dialogs, and closes", async () => {
    render(
      <PanelErrorBoundary name="Settings" variant="overlay">
        <Fragile />
      </PanelErrorBoundary>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("Settings stopped working");
    failing = false;
    await userEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("explains an error without a message", () => {
    function Empty(): never {
      throw new Error("");
    }
    render(
      <PanelErrorBoundary name="The History panel">
        <Empty />
      </PanelErrorBoundary>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("An unexpected error occurred. The rest of Qryvanta is not affected.");
  });
});
