import { Background, Controls, Handle, Position, ReactFlow, type Edge, type Node, type NodeProps } from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import { AlertTriangle, ChevronDown, ChevronRight } from "lucide-react";
import { createContext, memo, useContext, useEffect, useMemo, useRef, useState } from "react";
import { FitView, useColorMode } from "@/features/plan/PlanDiagram";
import { cn } from "@/lib/utils";
import {
  backend,
  Severity,
  type Finding,
  type QueryStructure,
  type RowChange,
  type RowCountOverlay,
  type RowCountStep,
  type Span,
  type StructureNode,
  type StructureStatement,
} from "@/services/backend";
import { editorPosition, type AnalysisTarget } from "@/stores/analysis-store";
import { useCursorStore } from "@/stores/cursor-store";
import {
  countsOf,
  countText,
  edgeLabel,
  findingsByNode,
  kindLabel,
  layoutStructure,
  nodeAt,
  offsetOf,
  statementAt,
  subKindLabel,
  visibleFindings,
  visibleId,
} from "./structure-model";

interface ViewState {
  selected: string | null;
  findings: Map<string, Finding[]>;
  toggle: (id: string) => void;
  /** Row counts by node; null before the analysis has an overlay. */
  counts: Map<string, RowCountStep> | null;
  /** Selects a finding's span in the editor. */
  revealFinding: (span: Span) => void;
}

// Selection, badges, counts and collapsing reach the nodes through context, so they never re-lay out.
const ViewContext = createContext<ViewState>({ selected: null, findings: new Map(), toggle: () => {}, counts: null, revealFinding: () => {} });

const countClass: Record<string, string> = {
  probe: "text-foreground",
  actual: "text-foreground",
  estimated: "italic text-muted-foreground",
  unavailable: "text-muted-foreground/70",
};

function RowCountLabel({ id }: { id: string }) {
  const { counts } = useContext(ViewContext);
  if (!counts) return null;
  const step = counts.get(id);
  const c = countText(step?.out);
  return (
    <span className={cn("shrink-0 normal-case", countClass[c.kind])} title={step?.out.detail || "Unavailable: nothing measured this step."} data-count={c.kind}>
      {c.text}
    </span>
  );
}

function ChangeChips({ changes }: { changes: RowChange[] }) {
  const { revealFinding } = useContext(ViewContext);
  return (
    <span className="flex min-w-0 gap-1 overflow-hidden">
      {changes.map((c, i) => {
        const findings = c.findings ?? [];
        const title = [c.detail, ...findings.map((f) => `${f.ruleId}: ${f.title}`)].join("\n");
        return (
          <button
            key={i}
            type="button"
            title={title}
            aria-label={`${c.label}, explained by ${findings.map((f) => f.ruleId).join(", ") || "a probe"}`}
            className={cn(
              "nodrag truncate rounded-sm px-1 text-[10px] font-semibold",
              c.kind === "multiplied" ? "bg-warning/15 text-warning" : "bg-destructive/15 text-destructive",
            )}
            onClick={(e) => {
              e.stopPropagation();
              if (findings[0]) revealFinding(findings[0].span);
            }}
          >
            {c.label}
          </button>
        );
      })}
    </span>
  );
}

interface StepData extends Record<string, unknown> {
  node: StructureNode;
  expanded: boolean;
  hidden: number;
}

const severityRank: Record<string, number> = {
  [Severity.SeverityCritical]: 0,
  [Severity.SeverityHigh]: 1,
  [Severity.SeverityMedium]: 2,
  [Severity.SeverityLow]: 3,
  [Severity.SeverityInformational]: 4,
};

function FindingBadge({ findings }: { findings: Finding[] }) {
  if (findings.length === 0) return null;
  const worst = Math.min(...findings.map((f) => severityRank[f.severity] ?? 4));
  const title = findings.map((f) => `${f.ruleId}: ${f.title}`).join("\n");
  return (
    <span
      title={title}
      aria-label={`${findings.length} finding${findings.length === 1 ? "" : "s"}: ${findings.map((f) => f.ruleId).join(", ")}`}
      className={cn(
        "ml-auto flex shrink-0 items-center gap-0.5 rounded-sm px-1 text-[10px] font-semibold",
        worst <= 1 ? "bg-destructive/15 text-destructive" : worst === 2 ? "bg-warning/15 text-warning" : "bg-info/15 text-info",
      )}
    >
      <AlertTriangle className="size-3" />
      {findings.length}
    </span>
  );
}

function Toggle({ id, expanded, label }: { id: string; expanded: boolean; label: string }) {
  const { toggle } = useContext(ViewContext);
  const Icon = expanded ? ChevronDown : ChevronRight;
  return (
    <button
      type="button"
      aria-label={`${expanded ? "Collapse" : "Expand"} ${label}`}
      aria-expanded={expanded}
      className="nodrag rounded-sm p-0.5 hover:bg-accent"
      onClick={(e) => {
        e.stopPropagation();
        toggle(id);
      }}
    >
      <Icon className="size-3" />
    </button>
  );
}

const StepNode = memo(function StepNode({ id, data }: NodeProps<Node<StepData>>) {
  const { selected, findings, counts } = useContext(ViewContext);
  const { node, expanded, hidden } = data;
  const changes = counts?.get(id)?.changes ?? [];
  const isSelected = selected === id;
  const badge = <FindingBadge findings={findings.get(id) ?? []} />;
  const flags = [node.correlated && "correlated", node.recursive && "recursive"].filter(Boolean) as string[];

  if (node.kind === "subgraph" && expanded) {
    return (
      <div
        aria-label={`${node.label}, ${subKindLabel[node.subKind ?? ""] ?? "subquery"}`}
        data-selected={isSelected || undefined}
        className={cn("h-full w-full rounded-md border border-dashed bg-muted/30 text-[11px]", isSelected && "ring-2 ring-primary")}
      >
        <Handle type="target" position={Position.Top} className="!size-1.5 !border-0 !bg-muted-foreground" />
        <div className="flex items-center gap-1 px-2 py-1">
          <Toggle id={id} expanded label={node.label} />
          <span className="font-semibold">{node.label}</span>
          {flags.map((f) => (
            <span key={f} className="rounded-sm bg-accent px-1 text-[10px] text-muted-foreground">
              {f}
            </span>
          ))}
          {badge}
        </div>
        <Handle type="source" position={Position.Bottom} className="!size-1.5 !border-0 !bg-muted-foreground" />
      </div>
    );
  }
  const kind = node.kind === "subgraph" ? (subKindLabel[node.subKind ?? ""] ?? "Subquery") : (kindLabel[node.kind] ?? node.kind);
  return (
    <div
      aria-label={`${node.label}, ${kind}`}
      data-selected={isSelected || undefined}
      title={node.detail || undefined}
      className={cn(
        "flex h-full w-full flex-col justify-center gap-0.5 rounded-md border bg-card px-2 py-1 text-[11px] shadow-sm",
        isSelected && "ring-2 ring-primary",
        node.kind === "opaque" && "border-dashed",
        node.kind === "output" && "border-primary/50",
      )}
    >
      <Handle type="target" position={Position.Top} className="!size-1.5 !border-0 !bg-muted-foreground" />
      <div className="flex items-center gap-1 text-[10px] text-muted-foreground uppercase">
        {node.kind === "subgraph" && <Toggle id={id} expanded={false} label={node.label} />}
        <span>{kind}</span>
        {flags.map((f) => (
          <span key={f} className="rounded-sm bg-accent px-1 normal-case">
            {f}
          </span>
        ))}
        {badge}
        <RowCountLabel id={id} />
      </div>
      <span className="truncate font-semibold leading-tight">{node.label}</span>
      {changes.length > 0 ? (
        <ChangeChips changes={changes} />
      ) : (
        (node.detail || hidden > 0) && (
          <span className="truncate font-mono text-[10px] text-muted-foreground">{hidden > 0 ? `${hidden} steps inside` : node.detail}</span>
        )
      )}
      <Handle type="source" position={Position.Bottom} className="!size-1.5 !border-0 !bg-muted-foreground" />
    </div>
  );
});

const nodeTypes = { step: StepNode };

interface DiagramProps {
  statement: StructureStatement;
  selected: string | null;
  findings: Finding[];
  counts: Map<string, RowCountStep> | null;
  onSelect: (node: StructureNode) => void;
  onRevealFinding: (span: Span) => void;
}

function StructureDiagram({ statement, selected, findings, counts, onSelect, onRevealFinding }: DiagramProps) {
  const colorMode = useColorMode();
  const container = useRef<HTMLDivElement>(null);
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(new Set());
  useEffect(() => setCollapsed(new Set()), [statement]);

  const { nodes, edges } = useMemo(() => {
    const layout = layoutStructure(statement, collapsed);
    const nodes: Node<StepData>[] = layout.nodes.map((n) => ({
      id: n.id,
      type: "step",
      position: { x: n.x, y: n.y },
      width: n.width,
      height: n.height,
      parentId: n.parentId,
      data: { node: n.node, expanded: n.expanded, hidden: n.hidden },
      draggable: false,
      connectable: false,
      zIndex: n.expanded ? 0 : 1,
    }));
    const edges: Edge[] = layout.edges.map((e) => {
      // Rows flow along the edge: the count of the step it leaves.
      const label = edgeLabel(e, counts);
      return {
        id: e.id,
        source: e.source,
        target: e.target,
        label: label ?? undefined,
        labelStyle: { fontSize: 10, fontStyle: label?.startsWith("~") ? "italic" : undefined },
        style: e.kind === "subquery" ? { strokeDasharray: "4 3" } : undefined,
        focusable: false,
        zIndex: 2,
      };
    });
    return { nodes, edges };
  }, [statement, collapsed, counts]);

  const byNode = useMemo(() => findingsByNode(statement, findings), [statement, findings]);
  const view = useMemo<ViewState>(
    () => ({
      selected: selected ? visibleId(statement, selected, collapsed) : null,
      findings: visibleFindings(statement, byNode, collapsed),
      toggle: (id) =>
        setCollapsed((c) => {
          const next = new Set(c);
          if (next.has(id)) next.delete(id);
          else next.add(id);
          return next;
        }),
      counts,
      revealFinding: onRevealFinding,
    }),
    [statement, selected, collapsed, byNode, counts, onRevealFinding],
  );

  return (
    <ViewContext.Provider value={view}>
      <div ref={container} className="relative h-full w-full" data-testid="structure-diagram">
        <ReactFlow
          colorMode={colorMode}
          nodes={nodes}
          edges={edges}
          nodeTypes={nodeTypes}
          onNodeClick={(_, node) => onSelect((node.data as StepData).node)}
          nodesDraggable={false}
          nodesConnectable={false}
          elementsSelectable={false}
          fitView
          minZoom={0.1}
          maxZoom={2}
          proOptions={{ hideAttribution: true }}
        >
          <Background gap={24} size={1} />
          <Controls showInteractive={false} />
          <FitView layoutKey={`${statement.span.offset}:${nodes.length}`} container={container} />
        </ReactFlow>
      </div>
    </ViewContext.Provider>
  );
}

export interface StructureViewProps {
  /** What was analyzed; the structure is that SQL's. */
  target: AnalysisTarget | null;
  /** Findings of the analysis, badged on their nodes. */
  findings: Finding[];
  /** The active editor tab; the cursor follows only while it is the analyzed text. */
  activeTab: { id: string; content: string } | null;
  onRevealRange: (line: number, column: number, length: number) => void;
  /** Row counts of the analysis's steps (probes, plans), or null before there are any. */
  rowCounts?: RowCountOverlay | null;
  /** A recorded structure (the history): shown as it is, without asking the backend. */
  recorded?: QueryStructure | null;
}

type Load = { state: "loading" } | { state: "done"; data: QueryStructure } | { state: "error"; error: string };

/**
 * The Structure view: the analyzed SQL's queries as graphs of their logical steps. Selecting a
 * step selects its clause in the editor; moving the cursor in the analyzed text selects the step.
 */
export function StructureView({ target, findings, activeTab, onRevealRange, rowCounts = null, recorded = null }: StructureViewProps) {
  const sql = target?.sql ?? null;
  const [load, setLoad] = useState<Load | null>(null);
  const [index, setIndex] = useState(0);
  const [selected, setSelected] = useState<string | null>(null);

  useEffect(() => {
    if (sql == null) {
      setLoad(null);
      return;
    }
    if (recorded) {
      setLoad({ state: "done", data: recorded });
      setIndex(0);
      setSelected(null);
      return;
    }
    const controller = new AbortController();
    setLoad({ state: "loading" });
    setIndex(0);
    setSelected(null);
    backend
      .queryStructure(sql, controller.signal)
      .then((data) => !controller.signal.aborted && setLoad({ state: "done", data }))
      .catch((err: unknown) => !controller.signal.aborted && setLoad({ state: "error", error: err instanceof Error ? err.message : String(err) }));
    return () => controller.abort();
  }, [sql, recorded]);

  const graph = load?.state === "done" ? load.data.graph : null;
  const statements = graph?.statements ?? [];
  const statement = statements[Math.min(index, statements.length - 1)] ?? null;
  const counts = useMemo(() => (rowCounts && statement ? countsOf(rowCounts, statement) : null), [rowCounts, statement]);
  // The analyzed text is still in the editor: positions can be mapped both ways.
  const current = !!target && activeTab?.id === target.tabId && activeTab.content === target.tabText;
  const start = target ? offsetOf(target.tabText, target.startLine, target.startColumn) : 0;

  // Revealing a clause moves the cursor to its start; that move must not reselect.
  const revealed = useRef<number | null>(null);
  const cursorTab = useCursorStore((s) => s.tabId);
  const cursor = useCursorStore((s) => s.offset);
  useEffect(() => {
    if (!graph || !current || cursorTab !== target?.tabId) return;
    if (revealed.current === cursor) {
      revealed.current = null;
      return;
    }
    const offset = cursor - start;
    if (offset < 0 || offset > (target?.sql.length ?? 0)) return;
    const i = statementAt(graph, offset);
    if (i < 0) return;
    setIndex(i);
    setSelected(nodeAt(graph.statements![i]!, offset)?.id ?? null);
    // Only cursor moves select; the other values are read as they are.
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only cursor moves select (see above)
  }, [cursor, cursorTab, graph]);

  if (!target) return <p className="px-7 pt-0.5 pb-3 text-xs text-muted-foreground">Nothing analyzed yet. Sources, joins, filters and grouping of the parsed query.</p>;
  if (!load || load.state === "loading") return <p className="px-7 pt-0.5 pb-3 text-xs text-muted-foreground">Reading the structure…</p>;
  if (load.state === "error") return <p className="px-7 pt-0.5 pb-3 text-xs text-destructive">{load.error}</p>;
  if (!load.data.available) return <p className="px-7 pt-0.5 pb-3 text-xs text-muted-foreground">The structure is unavailable: {load.data.reason}</p>;

  const reveal = (span: Span) => {
    if (!current) return;
    const at = editorPosition(target, span.line, span.column);
    revealed.current = start + span.offset;
    onRevealRange(at.line, at.column, span.length);
  };
  const select = (n: StructureNode) => {
    setSelected(n.id);
    reveal(n.span);
  };

  return (
    <div className="px-2 pb-2">
      <div className="flex flex-wrap items-center gap-2 px-5 pb-1.5 text-[11px] text-muted-foreground">
        {statements.length > 1 && (
          <select
            aria-label="Statement"
            className="h-6 rounded border bg-background px-1 text-xs text-foreground"
            value={Math.min(index, statements.length - 1)}
            onChange={(e) => {
              setIndex(Number(e.target.value));
              setSelected(null);
            }}
          >
            {statements.map((st, i) => (
              <option key={i} value={i}>
                {i + 1}. {st.kind.toUpperCase()} (line {st.span.line})
              </option>
            ))}
          </select>
        )}
        <span>Logical clause order: how SQL defines the result, not the order the server runs operators in (see the execution plan).</span>
        {load.data.syntaxErrors > 0 && <span className="text-warning">Batches with syntax errors are not shown.</span>}
        {!current && !recorded && <span>The text changed since it was analyzed: steps no longer select clauses.</span>}
      </div>
      {counts && (
        <p className="px-5 pb-1.5 text-[11px] text-muted-foreground" aria-label="Row count legend">
          Rows: <span className="text-foreground">12 · probe</span> measured by an approved probe,{" "}
          <span className="text-foreground">12 · actual</span> from the actual plan,{" "}
          <span className="italic">~12 · estimate</span> from the estimated plan, rows unavailable where nothing measured the
          step (never 0).
        </p>
      )}
      {statement ? (
        <div className="h-[28rem] rounded-md border">
          <StructureDiagram
            statement={statement}
            selected={selected}
            findings={findings}
            counts={counts}
            onSelect={select}
            onRevealFinding={reveal}
          />
        </div>
      ) : (
        <p className="px-5 text-xs text-muted-foreground">No SELECT, INSERT, UPDATE, DELETE or MERGE statement to show.</p>
      )}
    </div>
  );
}
