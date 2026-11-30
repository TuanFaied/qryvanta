import type { RowCountOverlay, StructureNode, StructureStatement } from "@/services/backend";

/** Test fixtures for the Structure view: two small statements with spans into SQL. */

export const SQL = "SELECT * FROM a LEFT JOIN b ON b.id = a.id WHERE b.x = 1";

export const spanOf = (text: string, from = 0) => {
  const offset = SQL.indexOf(text, from);
  if (offset < 0) throw new Error(`${text} not in SQL`);
  return { offset, length: text.length, line: 1, column: offset + 1 };
};

const node = (id: string, kind: string, label: string, span: ReturnType<typeof spanOf>, extra: Partial<StructureNode> = {}): StructureNode =>
  ({ id, kind, label, span, ...extra }) as StructureNode;

/** SELECT * FROM a LEFT JOIN b ON ... WHERE ...: two sources, the join, the filter, the select list, the output. */
export const joinStatement: StructureStatement = {
  batch: 0,
  kind: "select",
  span: { offset: 0, length: SQL.length, line: 1, column: 1 },
  nodes: [
    node("n1", "table", "a", spanOf("a ")),
    node("n2", "table", "b", spanOf("b ON")),
    node("n3", "join", "LEFT JOIN", spanOf("b ON b.id = a.id"), { joinType: "left", detail: "ON b.id = a.id" }),
    node("n4", "filter", "WHERE", spanOf("b.x = 1"), { detail: "b.x = 1" }),
    node("n5", "select", "SELECT 1 column", spanOf("*")),
    node("n6", "output", "Result", { offset: 0, length: SQL.length, line: 1, column: 1 }),
  ],
  edges: [
    { from: "n1", to: "n3", kind: "rows" },
    { from: "n2", to: "n3", kind: "rows" },
    { from: "n3", to: "n4", kind: "rows" },
    { from: "n4", to: "n5", kind: "rows" },
    { from: "n5", to: "n6", kind: "rows" },
  ],
} as StructureStatement;

/** A WHERE with an IN subquery: the subgraph n3 holds n4 and n5. */
export const subqueryStatement: StructureStatement = {
  batch: 0,
  kind: "select",
  span: { offset: 0, length: 60, line: 1, column: 1 },
  nodes: [
    node("n1", "table", "t", { offset: 14, length: 1, line: 1, column: 15 }),
    node("n2", "filter", "WHERE", { offset: 22, length: 30, line: 1, column: 23 }),
    node("n3", "subgraph", "IN subquery", { offset: 30, length: 21, line: 1, column: 31 }, { subKind: "subquery", correlated: true }),
    node("n4", "table", "u", { offset: 44, length: 1, line: 1, column: 45 }, { parent: "n3" }),
    node("n5", "select", "SELECT 1 column", { offset: 37, length: 1, line: 1, column: 38 }, { parent: "n3" }),
    node("n6", "select", "SELECT 1 column", { offset: 7, length: 1, line: 1, column: 8 }),
    node("n7", "output", "Result", { offset: 0, length: 60, line: 1, column: 1 }),
  ],
  edges: [
    { from: "n1", to: "n2", kind: "rows" },
    { from: "n4", to: "n5", kind: "rows" },
    { from: "n3", to: "n2", kind: "subquery" },
    { from: "n2", to: "n6", kind: "rows" },
    { from: "n6", to: "n7", kind: "rows" },
  ],
} as StructureStatement;

/** Row counts of joinStatement: a probe counts a, the actual plan counts the join and the output,
 * the select list has an estimate, b and the filter are unavailable, and the join drops rows. */
export const joinCounts: RowCountOverlay = {
  statements: [
    {
      batch: 0,
      span: { offset: 0, length: SQL.length, line: 1, column: 1 },
      steps: [
        { node: "n1", out: { rows: 12, source: "probe", detail: "Probe p1: a has 12 rows (measured)." }, changes: [] },
        { node: "n2", out: { rows: null, detail: "Unavailable: no probe or plan operator measures this step." }, changes: [] },
        {
          node: "n3",
          out: { rows: 9, source: "actual", detail: "Actual plan: Nested Loops (node 1), 9 rows." },
          changes: [
            {
              kind: "dropped",
              label: "−3 a rows",
              rows: 3,
              source: "probe",
              detail: "Probe p1: 3 of 12 a rows have no match.",
              findings: [{ ruleId: "QRY-JOIN-005", title: "INNER JOIN drops rows", span: spanOf("b.id = a.id") }],
            },
          ],
        },
        { node: "n4", out: { rows: null, detail: "Unavailable: no probe or plan operator measures this step." }, changes: [] },
        { node: "n5", out: { rows: 8.5, source: "estimated", detail: "Estimated plan: Compute Scalar (node 0), 8.5 rows." }, changes: [] },
        { node: "n6", out: { rows: 1, source: "actual", detail: "Actual plan: root, 1 row." }, changes: [] },
      ],
    },
  ],
} as unknown as RowCountOverlay;
