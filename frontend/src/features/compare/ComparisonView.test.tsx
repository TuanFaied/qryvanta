import { fireEvent, render, screen, within } from "@testing-library/react";
import { afterAll, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { ComparisonResult } from "@/services/backend";
import { ComparisonView } from "./ComparisonView";
import { keyResult, left, multiLeft, multiRight, multisetResult, right } from "./compare-fixtures";

const copied = vi.hoisted(() => ({ text: [] as string[] }));
vi.mock("@/utils/clipboard", () => ({
  copyText: async (t: string) => {
    copied.text.push(t);
    return true;
  },
}));

beforeEach(() => (copied.text = []));

// jsdom has no layout; the virtualizer reads the scroll container's clientWidth/Height (0×0 there).
const original = {
  w: Object.getOwnPropertyDescriptor(Element.prototype, "clientWidth"),
  h: Object.getOwnPropertyDescriptor(Element.prototype, "clientHeight"),
};
beforeAll(() => {
  Object.defineProperty(Element.prototype, "clientWidth", { configurable: true, get: () => 1000 });
  Object.defineProperty(Element.prototype, "clientHeight", { configurable: true, get: () => 600 });
});
afterAll(() => {
  if (original.w) Object.defineProperty(Element.prototype, "clientWidth", original.w);
  if (original.h) Object.defineProperty(Element.prototype, "clientHeight", original.h);
});

const grid = (side: "Left" | "Right") => screen.getByRole("grid", { name: `${side} result` });
const kinds = (side: "Left" | "Right") =>
  within(grid(side))
    .getAllByRole("row")
    .slice(1)
    .map((r) => r.getAttribute("data-kind"));

describe("ComparisonView", () => {
  it("key mode: aligns rows side by side and highlights changed cells", () => {
    render(<ComparisonView left={left} right={right} result={keyResult} error={null} running={false} />);
    expect(screen.getByLabelText("Verdict")).toHaveTextContent("The results differ.");
    expect(screen.getByText(/Compared by key on EmployeeID/)).toBeInTheDocument();
    expect(screen.getByLabelText("Summary")).toHaveTextContent("1 same1 changed1 added0 removed0 duplicate keys");
    expect(kinds("Left")).toEqual(["same", "changed", "added"]);
    expect(kinds("Right")).toEqual(["same", "changed", "added"]);
    // The added row has no left counterpart.
    expect(within(grid("Left")).getAllByRole("row")[3]).toHaveTextContent("not on the left");
    const changed = within(grid("Right")).getAllByRole("row")[2]!;
    const cells = within(changed).getAllByRole("gridcell");
    expect(cells.map((c) => c.getAttribute("data-changed"))).toEqual([null, null, "true"]);
    expect(cells[2]).toHaveTextContent("Finance");
    expect(screen.getByText(/Strings compare exactly/)).toBeInTheDocument();
  });

  it("filters to differences only", () => {
    render(<ComparisonView left={left} right={right} result={keyResult} error={null} running={false} />);
    fireEvent.click(screen.getByLabelText("Only differences"));
    expect(kinds("Left")).toEqual(["changed", "added"]);
  });

  it("multiset mode: shows duplicate counts and warns that a truncated comparison is incomplete", () => {
    render(<ComparisonView left={multiLeft} right={multiRight} result={multisetResult} error={null} running={false} />);
    expect(screen.getByRole("alert")).toHaveTextContent("The comparison is incomplete.");
    expect(screen.getByRole("alert")).toHaveTextContent("left result was truncated");
    expect(screen.getByLabelText("Verdict")).toHaveTextContent("The results differ.");
    expect(screen.getByLabelText("Summary")).toHaveTextContent("2 same0 more on the right2 more on the left");
    expect(within(grid("Left")).getAllByText("3× left, 1× right")).toHaveLength(3);
    expect(kinds("Right")).toEqual(["same", "same", "removed", "removed"]);
  });

  it("selected-columns mode lists only the compared columns", () => {
    const result = {
      ...keyResult,
      mode: "columns",
      columns: [keyResult.columns![1]!],
      summary: { ...keyResult.summary, same: 2, changed: 0, added: 1 },
      aligned: [
        { kind: "same", left: 0, right: 0 },
        { kind: "same", left: 1, right: 1 },
        { kind: "added", left: -1, right: 2 },
      ],
    } as unknown as ComparisonResult;
    render(<ComparisonView left={left} right={right} result={result} error={null} running={false} />);
    expect(screen.getByText(/Compared selected columns/)).toBeInTheDocument();
    expect(within(grid("Left")).getAllByRole("columnheader").map((h) => h.textContent)).toEqual(["Change", "Name"]);
  });

  it("scrolls both sides together", () => {
    render(<ComparisonView left={left} right={right} result={keyResult} error={null} running={false} />);
    grid("Left").scrollTop = 48;
    fireEvent.scroll(grid("Left"));
    expect(grid("Right").scrollTop).toBe(48);
    // The echo from the right side does not bounce back.
    fireEvent.scroll(grid("Right"));
    grid("Right").scrollTop = 96;
    fireEvent.scroll(grid("Right"));
    expect(grid("Left").scrollTop).toBe(96);
  });

  it("copies the differences as TSV", async () => {
    render(<ComparisonView left={left} right={right} result={keyResult} error={null} running={false} />);
    fireEvent.click(screen.getByRole("button", { name: /Copy differences/ }));
    await screen.findByText("Copied");
    expect(copied.text[0]).toContain("Added\tright\t3\tKamal");
  });

  it("reports columns that cannot be compared, and says when there is nothing to show", () => {
    const { rerender } = render(
      <ComparisonView left={left} right={right} result={null} error="columns ID (INT) and ID (NVARCHAR) have incompatible types" running={false} />,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("cannot be compared: columns ID (INT) and ID (NVARCHAR)");
    rerender(<ComparisonView left={null} right={null} result={null} error={null} running={false} />);
    expect(screen.getByText("No comparison")).toBeInTheDocument();
    const equal = { ...keyResult, equal: true, aligned: [{ kind: "same", left: 0, right: 0 }] } as unknown as ComparisonResult;
    rerender(<ComparisonView left={left} right={right} result={equal} error={null} running={false} />);
    expect(screen.getByLabelText("Verdict")).toHaveTextContent("The results are equal.");
    fireEvent.click(screen.getByLabelText("Only differences"));
    expect(screen.getByText("No differences")).toBeInTheDocument();
  });
});
