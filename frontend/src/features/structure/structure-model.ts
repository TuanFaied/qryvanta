import type {
  Finding,
  RowCount,
  RowCountOverlay,
  RowCountStep,
  Span,
  StructureEdge,
  StructureGraph,
  StructureNode,
  StructureStatement,
} from "@/services/backend";

/**
 * Pure helpers for the Structure view: a nested layered layout (subgraphs drawn as boxes around
 * their steps, or collapsed to one node), the node at a position of the SQL, and which findings
 * belong to which nodes. The graph is in logical clause order, not operator order (D9).
 */

export const NODE_WIDTH = 190;
export const NODE_HEIGHT = 58;
const COLUMN_GAP = 18;
const ROW_GAP = 34;
/** Space inside a subgraph box: its header above the steps, and padding around them. */
export const GROUP_HEADER = 30;
export const GROUP_PAD = 14;

export interface LaidOutNode {
  id: string;
  node: StructureNode;
  /** Position relative to the parent box (or the canvas at the top level). */
  x: number;
  y: number;
  width: number;
  height: number;
  /** The expanded subgraph box this node is drawn in. */
  parentId?: string;
  /** For subgraphs: drawn as a box around its steps (false: collapsed to one node). */
  expanded: boolean;
  /** For collapsed subgraphs: how many steps are hidden inside. */
  hidden: number;
}

export interface LaidOutEdge {
  id: string;
  source: string;
  target: string;
  kind: string;
}

interface Size {
  width: number;
  height: number;
}

// The generated types allow null lists; the backend wrapper never returns them.
const nodesOf = (st: StructureStatement): StructureNode[] => st.nodes ?? [];
const edgesOf = (st: StructureStatement): StructureEdge[] => st.edges ?? [];

interface Placed {
  n: StructureNode;
  x: number;
  y: number;
  size: Size;
  inner?: ScopeLayout;
}

interface ScopeLayout {
  placed: Placed[];
  size: Size;
}

/** Index of a node's ID, for stable ordering ("n12" → 12). */
const order = (id: string) => Number(id.slice(1)) || 0;

function byParent(st: StructureStatement): Map<string, StructureNode[]> {
  const m = new Map<string, StructureNode[]>();
  for (const n of nodesOf(st)) {
    const key = n.parent ?? "";
    if (!m.has(key)) m.set(key, []);
    m.get(key)!.push(n);
  }
  return m;
}

/** The node drawn for id: itself, or its outermost collapsed subgraph. */
export function visibleId(st: StructureStatement, id: string, collapsed: ReadonlySet<string>): string {
  const byId = new Map(nodesOf(st).map((n) => [n.id, n]));
  let visible = id;
  for (let n = byId.get(id); n?.parent; n = byId.get(n.parent)) {
    if (collapsed.has(n.parent)) visible = n.parent;
  }
  return visible;
}

/**
 * Lays a statement out top to bottom in logical order (the analysis panel is tall and narrow):
 * within each box, a step's row is one after its latest input, and a source sits just above the
 * step that uses it. Each row is centred. Subgraphs not in collapsed are boxes sized to their
 * steps. Parents come before their children, as React Flow
 * requires.
 */
export function layoutStructure(st: StructureStatement | null, collapsed: ReadonlySet<string>) {
  const nodes: LaidOutNode[] = [];
  const edges: LaidOutEdge[] = [];
  if (!st) return { nodes, edges };
  const members = byParent(st);
  const inEdges = new Map<string, StructureEdge[]>();
  const outEdges = new Map<string, StructureEdge[]>();
  for (const e of edgesOf(st)) {
    if (!inEdges.has(e.to)) inEdges.set(e.to, []);
    inEdges.get(e.to)!.push(e);
    if (!outEdges.has(e.from)) outEdges.set(e.from, []);
    outEdges.get(e.from)!.push(e);
  }
  const countInside = (id: string): number => (members.get(id) ?? []).reduce((sum, c) => sum + 1 + countInside(c.id), 0);

  // Lays out one box's steps; returns their positions (relative to the box's content) and size.
  const layoutScope = (scope: string): ScopeLayout => {
    const list = members.get(scope) ?? [];
    const inScope = new Set(list.map((n) => n.id));
    const rank = new Map<string, number>();
    const rankOf = (id: string, seen = new Set<string>()): number => {
      const known = rank.get(id);
      if (known !== undefined) return known;
      if (seen.has(id)) return 0;
      seen.add(id);
      const preds = (inEdges.get(id) ?? []).filter((e) => inScope.has(e.from));
      const r = preds.length === 0 ? 0 : Math.max(...preds.map((e) => rankOf(e.from, seen) + 1));
      rank.set(id, r);
      return r;
    };
    for (const n of list) rankOf(n.id);
    // A step without inputs (a source, a subquery) sits just before the step that uses it.
    for (const n of list) {
      const preds = (inEdges.get(n.id) ?? []).filter((e) => inScope.has(e.from));
      const succs = (outEdges.get(n.id) ?? []).filter((e) => inScope.has(e.to));
      if (preds.length === 0 && succs.length > 0) {
        rank.set(n.id, Math.max(0, Math.min(...succs.map((e) => rank.get(e.to)!)) - 1));
      }
    }
    const sized = list.map((n) => {
      if (n.kind === "subgraph" && !collapsed.has(n.id) && (members.get(n.id) ?? []).length > 0) {
        const inner = layoutScope(n.id);
        return { n, inner, size: { width: inner.size.width + 2 * GROUP_PAD, height: inner.size.height + GROUP_HEADER + GROUP_PAD } };
      }
      return { n, inner: undefined, size: { width: NODE_WIDTH, height: NODE_HEIGHT } };
    });
    const rows = new Map<number, typeof sized>();
    for (const s of sized) {
      const r = rank.get(s.n.id) ?? 0;
      if (!rows.has(r)) rows.set(r, []);
      rows.get(r)!.push(s);
    }
    const ordered = [...rows.keys()].sort((a, b) => a - b).map((r) => rows.get(r)!.sort((a, b) => order(a.n.id) - order(b.n.id)));
    const rowWidth = (row: typeof sized) => row.reduce((w, s) => w + s.size.width, 0) + COLUMN_GAP * (row.length - 1);
    const width = Math.max(0, ...ordered.map(rowWidth));
    const placed: Placed[] = [];
    let y = 0;
    for (const row of ordered) {
      let x = (width - rowWidth(row)) / 2;
      for (const s of row) {
        placed.push({ n: s.n, x, y, size: s.size, inner: s.inner });
        x += s.size.width + COLUMN_GAP;
      }
      y += Math.max(...row.map((s) => s.size.height)) + ROW_GAP;
    }
    return { placed, size: { width, height: Math.max(0, y - ROW_GAP) } };
  };

  const emit = (scope: ScopeLayout, parentId: string | undefined, dx: number, dy: number) => {
    for (const p of scope.placed) {
      const expanded = !!p.inner;
      nodes.push({
        id: p.n.id,
        node: p.n,
        x: p.x + dx,
        y: p.y + dy,
        width: p.size.width,
        height: p.size.height,
        parentId,
        expanded,
        hidden: p.n.kind === "subgraph" && !expanded ? countInside(p.n.id) : 0,
      });
      if (p.inner) emit(p.inner, p.n.id, GROUP_PAD, GROUP_HEADER);
    }
  };
  emit(layoutScope(""), undefined, 0, 0);

  const shown = new Set(nodes.map((n) => n.id));
  const seen = new Set<string>();
  for (const e of edgesOf(st)) {
    const source = visibleId(st, e.from, collapsed);
    const target = visibleId(st, e.to, collapsed);
    const id = `${source}-${target}`;
    if (source === target || !shown.has(source) || !shown.has(target) || seen.has(id)) continue;
    seen.add(id);
    edges.push({ id, source, target, kind: e.kind });
  }
  return { nodes, edges };
}

const contains = (outer: Span, offset: number) => offset >= outer.offset && offset <= outer.offset + outer.length;
const covers = (outer: Span, inner: Span) => inner.offset >= outer.offset && inner.offset + inner.length <= outer.offset + outer.length;

/** The node with the smallest span at offset (the earliest on ties), or null. */
export function nodeAt(st: StructureStatement, offset: number): StructureNode | null {
  let best: StructureNode | null = null;
  for (const n of nodesOf(st)) {
    if (!contains(n.span, offset)) continue;
    if (!best || n.span.length < best.span.length) best = n;
  }
  return best;
}

/** The index of the statement whose span holds offset, or -1. */
export function statementAt(graph: StructureGraph, offset: number): number {
  return (graph.statements ?? []).findIndex((st) => contains(st.span, offset));
}

/** The node with the smallest span covering span, or null. */
function nodeCovering(st: StructureStatement, span: Span): StructureNode | null {
  let best: StructureNode | null = null;
  for (const n of nodesOf(st)) {
    if (!covers(n.span, span)) continue;
    if (!best || n.span.length < best.span.length) best = n;
  }
  return best;
}

/**
 * The findings of each node of a statement. A finding belongs to the node whose span covers its
 * own span most closely, and to the nodes its query evidence and its correction point at: a LEFT
 * JOIN cancelled by WHERE shows on the filter and on the join.
 */
export function findingsByNode(st: StructureStatement, findings: Finding[]): Map<string, Finding[]> {
  const out = new Map<string, Finding[]>();
  for (const f of findings) {
    if (!covers(st.span, f.span)) continue;
    const spans: Span[] = [f.span];
    for (const e of f.evidence ?? []) if (e.static) spans.push(e.static.span);
    if (f.correction) spans.push(f.correction.span);
    const ids = new Set<string>();
    for (const s of spans) {
      const n = nodeCovering(st, s);
      if (n) ids.add(n.id);
    }
    for (const id of ids) {
      if (!out.has(id)) out.set(id, []);
      out.get(id)!.push(f);
    }
  }
  return out;
}

/** Findings of a node and of everything drawn inside it while it is collapsed. */
export function visibleFindings(
  st: StructureStatement,
  byNode: Map<string, Finding[]>,
  collapsed: ReadonlySet<string>,
): Map<string, Finding[]> {
  const out = new Map<string, Finding[]>();
  for (const [id, fs] of byNode) {
    const v = visibleId(st, id, collapsed);
    const list = out.get(v) ?? [];
    for (const f of fs) if (!list.includes(f)) list.push(f);
    out.set(v, list);
  }
  return out;
}

/** The UTF-16 offset of a 1-based line and column in text. */
export function offsetOf(text: string, line: number, column: number): number {
  let offset = 0;
  for (let l = 1; l < line; l++) {
    const next = text.indexOf("\n", offset);
    if (next < 0) return text.length;
    offset = next + 1;
  }
  return Math.min(offset + column - 1, text.length);
}

/** A short name for a node's kind, shown above its label. */
export const kindLabel: Record<string, string> = {
  table: "Table or view",
  cte: "CTE reference",
  function: "Function",
  variable: "Table variable",
  values: "Values",
  join: "Join",
  filter: "Filter",
  groupBy: "Grouping",
  having: "Group filter",
  window: "Window",
  select: "Select list",
  distinct: "Distinct",
  orderBy: "Order",
  top: "Limit",
  setOp: "Set operation",
  output: "Output",
  subgraph: "Subquery",
  opaque: "Not described",
};

export const subKindLabel: Record<string, string> = { cte: "CTE", derived: "Derived table", subquery: "Subquery" };

/** The row counts of a statement's steps, by node; empty without an overlay for it. */
export function countsOf(overlay: RowCountOverlay | null | undefined, st: StructureStatement): Map<string, RowCountStep> {
  const out = new Map<string, RowCountStep>();
  const match = (overlay?.statements ?? []).find(
    (o) => o.batch === st.batch && o.span.offset === st.span.offset && o.span.length === st.span.length,
  );
  for (const step of match?.steps ?? []) out.set(step.node, step);
  return out;
}

function formatRows(rows: number): string {
  const whole = Number.isInteger(rows);
  return rows.toLocaleString("en-US", { maximumFractionDigits: whole ? 0 : 1 });
}

export const sourceLabel: Record<string, string> = {
  probe: "probe",
  actual: "actual plan",
  estimated: "estimate",
};

/**
 * How a count reads on the graph. Estimates are marked "~" and say so; a step nothing measured
 * reads "rows unavailable", never a number (D6).
 */
export function countText(c: RowCount | undefined): { text: string; edge: string | null; kind: "probe" | "actual" | "estimated" | "unavailable" } {
  if (!c || c.rows == null) return { text: "rows unavailable", edge: null, kind: "unavailable" };
  const n = formatRows(c.rows);
  const unit = c.rows === 1 ? "row" : "rows";
  switch (c.source) {
    case "probe":
      return { text: `${n} ${unit} · probe`, edge: n, kind: "probe" };
    case "actual":
      return { text: `${n} ${unit} · actual`, edge: n, kind: "actual" };
    default:
      return { text: `~${n} ${unit} · estimate`, edge: `~${n} est.`, kind: "estimated" };
  }
}

/** The label of an edge: the rows of the step it leaves (rows edges only); none when unavailable. */
export function edgeLabel(e: LaidOutEdge, counts: Map<string, RowCountStep> | null): string | null {
  if (e.kind !== "rows" || !counts) return null;
  return countText(counts.get(e.source)?.out).edge;
}

