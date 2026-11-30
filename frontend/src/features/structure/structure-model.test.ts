import { describe, expect, it } from "vitest";
import type { Finding } from "@/services/backend";
import { joinCounts, joinStatement, spanOf, subqueryStatement } from "./structure-fixtures";
import { countsOf, countText, edgeLabel, findingsByNode, layoutStructure, nodeAt, offsetOf, statementAt, visibleFindings, visibleId } from "./structure-model";

const finding = (ruleId: string, span: ReturnType<typeof spanOf>, extra: Partial<Finding> = {}): Finding =>
  ({ ruleId, title: ruleId, severity: "high", classification: "confirmed", explanation: "", span, evidence: [], ...extra }) as Finding;

describe("layoutStructure", () => {
  it("lays steps out top to bottom in logical order, sources side by side above their join", () => {
    const { nodes, edges } = layoutStructure(joinStatement, new Set());
    const y = Object.fromEntries(nodes.map((n) => [n.id, n.y]));
    const x = Object.fromEntries(nodes.map((n) => [n.id, n.x]));
    expect(y.n1).toBe(y.n2);
    expect(x.n1! < x.n2!).toBe(true);
    expect(y.n1! < y.n3! && y.n3! < y.n4! && y.n4! < y.n5! && y.n5! < y.n6!).toBe(true);
    // Rows are centred: the join sits under the middle of its two sources.
    expect(x.n3! + 95).toBeCloseTo((x.n1! + x.n2! + 190) / 2);
    expect(edges.map((e) => e.id)).toEqual(["n1-n3", "n2-n3", "n3-n4", "n4-n5", "n5-n6"]);
  });

  it("draws an expanded subgraph as a box around its steps, before them", () => {
    const { nodes } = layoutStructure(subqueryStatement, new Set());
    const ids = nodes.map((n) => n.id);
    expect(ids.indexOf("n3")).toBeLessThan(ids.indexOf("n4"));
    const box = nodes.find((n) => n.id === "n3")!;
    const inside = nodes.filter((n) => n.parentId === "n3");
    expect(inside.map((n) => n.id).sort()).toEqual(["n4", "n5"]);
    for (const n of inside) {
      expect(n.x + n.width).toBeLessThanOrEqual(box.width);
      expect(n.y + n.height).toBeLessThanOrEqual(box.height);
    }
    expect(box.expanded).toBe(true);
  });

  it("collapses a subgraph to one node and reroutes its edges", () => {
    const { nodes, edges } = layoutStructure(subqueryStatement, new Set(["n3"]));
    expect(nodes.map((n) => n.id)).not.toContain("n4");
    const box = nodes.find((n) => n.id === "n3")!;
    expect(box.expanded).toBe(false);
    expect(box.hidden).toBe(2);
    expect(edges.map((e) => e.id)).toContain("n3-n2");
    expect(edges.every((e) => e.source !== "n4" && e.target !== "n5")).toBe(true);
    expect(visibleId(subqueryStatement, "n5", new Set(["n3"]))).toBe("n3");
  });
});

describe("positions", () => {
  it("finds the smallest node at an offset", () => {
    expect(nodeAt(joinStatement, spanOf("b.x").offset)?.id).toBe("n4");
    expect(nodeAt(joinStatement, spanOf("b ON").offset)?.id).toBe("n2");
    expect(nodeAt(joinStatement, spanOf("ON b.id").offset + 4)?.id).toBe("n3");
    expect(nodeAt(joinStatement, 3)?.id).toBe("n6");
    expect(statementAt({ version: 1, order: "logical", statements: [joinStatement] }, 3)).toBe(0);
    expect(statementAt({ version: 1, order: "logical", statements: [joinStatement] }, 999)).toBe(-1);
  });

  it("converts lines and columns to offsets", () => {
    expect(offsetOf("ab\ncd\nef", 1, 1)).toBe(0);
    expect(offsetOf("ab\ncd\nef", 2, 2)).toBe(4);
    expect(offsetOf("ab\r\ncd", 2, 1)).toBe(4);
    expect(offsetOf("ab", 5, 1)).toBe(2);
  });
});

describe("findingsByNode", () => {
  it("puts a LEFT JOIN cancelled by WHERE on the filter and the join", () => {
    const f = finding("QRY-JOIN-002", spanOf("b.x = 1"), {
      evidence: [{ kind: "static", summary: "", static: { span: spanOf("b ON"), text: "b" } }],
      correction: { description: "", span: spanOf("b.id = a.id"), replacement: "" },
    } as Partial<Finding>);
    const byNode = findingsByNode(joinStatement, [f]);
    expect([...byNode.keys()].sort()).toEqual(["n2", "n3", "n4"]);
  });

  it("ignores findings of other statements and shows hidden ones on the collapsed box", () => {
    const outside = finding("QRY-NULL-001", { offset: 200, length: 3, line: 3, column: 1 });
    expect(findingsByNode(joinStatement, [outside]).size).toBe(0);
    const inner = finding("QRY-NULL-002", { offset: 44, length: 1, line: 1, column: 45 });
    const byNode = findingsByNode(subqueryStatement, [inner]);
    expect([...byNode.keys()]).toEqual(["n4"]);
    expect([...visibleFindings(subqueryStatement, byNode, new Set(["n3"])).keys()]).toEqual(["n3"]);
  });
});

describe("row counts", () => {
  it("labels each count with its source, and nothing measured as unavailable", () => {
    const counts = countsOf(joinCounts, joinStatement);
    expect(countText(counts.get("n1")?.out)).toEqual({ text: "12 rows · probe", edge: "12", kind: "probe" });
    expect(countText(counts.get("n3")?.out)).toEqual({ text: "9 rows · actual", edge: "9", kind: "actual" });
    expect(countText(counts.get("n5")?.out)).toEqual({ text: "~8.5 rows · estimate", edge: "~8.5 est.", kind: "estimated" });
    expect(countText(counts.get("n6")?.out).text).toBe("1 row · actual");
    // Unavailable is never shown as a number, not even 0.
    expect(countText(counts.get("n2")?.out)).toEqual({ text: "rows unavailable", edge: null, kind: "unavailable" });
    expect(countText(undefined).kind).toBe("unavailable");
    expect(countText({ rows: 0, source: "actual", detail: "" } as never).text).toBe("0 rows · actual");
    expect(countText({ rows: 12345, source: "probe", detail: "" } as never).text).toBe("12,345 rows · probe");
  });

  it("matches the overlay to its statement by batch and span", () => {
    expect(countsOf(joinCounts, joinStatement).size).toBe(6);
    expect(countsOf(joinCounts, { ...joinStatement, batch: 1 }).size).toBe(0);
    expect(countsOf(null, joinStatement).size).toBe(0);
  });

  it("labels rows edges with the rows of the step they leave", () => {
    const counts = countsOf(joinCounts, joinStatement);
    const labels = layoutStructure(joinStatement, new Set()).edges.map((e) => edgeLabel(e, counts));
    // n1→n3 (12 probe), n2→n3 (unavailable: no label, never 0), n3→n4 (9), n4→n5 (unavailable), n5→n6 (~8.5 est.)
    expect(labels).toEqual(["12", null, "9", null, "~8.5 est."]);
    expect(edgeLabel({ id: "x", source: "n1", target: "n2", kind: "subquery" }, counts)).toBeNull();
    expect(edgeLabel({ id: "x", source: "n1", target: "n2", kind: "rows" }, null)).toBeNull();
  });
});
