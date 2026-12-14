/**
 * Left-to-right tidy layout for the agent canvas.
 *
 * Dagre places the main flow left to right. Edges of one node are inserted by
 * handle position, then by the target's current place. The order heuristic
 * stays off, so insertion order is the vertical order. Tool and bottom-agent
 * links form a top-to-bottom cluster under their parent. Separate components
 * stack vertically. The result keeps the original corner and snaps each
 * connection handle to the 16px grid.
 *
 * Stored positions use nodeOrigin [0.5, 0]: x is the horizontal center, y the top.
 */
import dagre from '@dagrejs/dagre';
import type { Edge, Node } from '@xyflow/react';

const GRID_SIZE = 16;
const NODE_X_SPACING = GRID_SIZE * 8;
const NODE_Y_SPACING = GRID_SIZE * 8;
const AI_X_SPACING = GRID_SIZE * 3;
const AI_Y_SPACING = GRID_SIZE * 8;
const SUBGRAPH_SPACING = GRID_SIZE * 8;
const GROUP_PADDING = { top: 64, right: 48, bottom: 48, left: 48 };
const DEFAULT_SIZE = { width: 200, height: 100 };
const SUB_HANDLES = new Set(['tool', 'agentBottom']);

export type HandleY = (nodeId: string, handleId?: string | null) => number;

type Point = { x: number; y: number };
type Size = { width: number; height: number };
type Box = Size & Point;

type FlowEdge = {
  source: string;
  target: string;
  sourceHandle?: string | null;
};

const sizeOf = (node: Node): Size => ({
  width: node.measured?.width ?? node.width ?? DEFAULT_SIZE.width,
  height: node.measured?.height ?? node.height ?? DEFAULT_SIZE.height,
});

function ignored(node: Node): boolean {
  return (
    node.type === 'noteNode' ||
    node.type === 'placeholderNode' ||
    node.data?.label === 'Note' ||
    node.data?.label === 'Placeholder'
  );
}

function topLeft(node: Node, size: Size): Point {
  return { x: node.position.x - size.width / 2, y: node.position.y };
}

function snap(value: number): number {
  return Math.round(value / GRID_SIZE) * GRID_SIZE;
}

function composite(boxes: Box[]): Box {
  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  for (const box of boxes) {
    minX = Math.min(minX, box.x);
    minY = Math.min(minY, box.y);
    maxX = Math.max(maxX, box.x + box.width);
    maxY = Math.max(maxY, box.y + box.height);
  }
  if (!Number.isFinite(minX)) return { x: 0, y: 0, width: 0, height: 0 };
  return { x: minX, y: minY, width: maxX - minX, height: maxY - minY };
}

function boxFromDagre(node: {
  x: number;
  y: number;
  width: number;
  height: number;
}): Box {
  return {
    x: node.x - node.width / 2,
    y: node.y - node.height / 2,
    width: node.width,
    height: node.height,
  };
}

function graphBounds(graph: dagre.graphlib.Graph): Box {
  return composite(graph.nodes().map((id) => boxFromDagre(graph.node(id))));
}

function intersects(container: Box, target: Box, padding = 0): boolean {
  const x = target.x - padding;
  const y = target.y - padding;
  const width = target.width + padding * 2;
  const height = target.height + padding * 2;
  return !(
    x + width < container.x ||
    x > container.x + container.width ||
    y + height < container.y ||
    y > container.y + container.height
  );
}

function placeWithDagre(
  nodes: Node[],
  edges: Edge[],
  sizes: Map<string, Size>,
  handleY: HandleY,
): Map<string, Box> {
  const ids = new Set(nodes.map((node) => node.id));
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const pointOf = (id: string): Point => {
    const node = byId.get(id);
    const size = sizes.get(id) ?? DEFAULT_SIZE;
    return node ? topLeft(node, size) : { x: 0, y: 0 };
  };

  const local = edges.filter(
    (edge) =>
      ids.has(edge.source) &&
      ids.has(edge.target) &&
      edge.source !== edge.target,
  );
  const subEdges = local.filter((edge) =>
    SUB_HANDLES.has(edge.sourceHandle ?? ''),
  );
  const mainEdges = local.filter(
    (edge) => !SUB_HANDLES.has(edge.sourceHandle ?? ''),
  );
  const incomingMain = new Set(mainEdges.map((edge) => edge.target));
  const subOnly = new Set(
    subEdges
      .filter((edge) => !incomingMain.has(edge.target))
      .map((edge) => edge.target),
  );

  const graph = new dagre.graphlib.Graph();
  graph.setDefaultEdgeLabel(() => ({}));

  const incoming = new Set(mainEdges.map((edge) => edge.target));
  const orderedNodes = [...nodes].sort((a, b) => {
    const aIn = incoming.has(a.id);
    const bIn = incoming.has(b.id);
    if (!aIn && bIn) return -1;
    if (aIn && !bIn) return 1;
    const pa = pointOf(a.id);
    const pb = pointOf(b.id);
    return pa.y - pb.y || pa.x - pb.x;
  });
  for (const node of orderedNodes) {
    const size = sizes.get(node.id) ?? DEFAULT_SIZE;
    const origin = pointOf(node.id);
    graph.setNode(node.id, {
      width: size.width,
      height: size.height,
      x: origin.x + size.width / 2,
      y: origin.y + size.height / 2,
    });
  }

  const flowEdges: FlowEdge[] = [
    ...mainEdges.map((edge) => ({
      source: edge.source,
      target: edge.target,
      sourceHandle: edge.sourceHandle,
    })),
    ...subEdges.map((edge) => ({
      source: edge.target,
      target: edge.source,
      sourceHandle: edge.sourceHandle,
    })),
  ];
  flowEdges.sort((a, b) => {
    if (a.source === b.source) {
      const delta =
        handleY(a.source, a.sourceHandle) - handleY(b.source, b.sourceHandle);
      if (delta !== 0) return delta;
    }
    const ta = pointOf(a.target);
    const tb = pointOf(b.target);
    if (ta.y !== tb.y) return ta.y - tb.y;
    if (ta.x !== tb.x) return ta.x - tb.x;
    const sa = pointOf(a.source);
    const sb = pointOf(b.source);
    return sa.y - sb.y || sa.x - sb.x;
  });
  for (const edge of flowEdges) graph.setEdge(edge.source, edge.target);

  const components = dagre.graphlib.alg.components(graph);
  const subgraphs = components.map((nodeIds) => {
    const subgraph = new dagre.graphlib.Graph();
    subgraph.setGraph({
      rankdir: 'LR',
      edgesep: NODE_Y_SPACING,
      nodesep: NODE_Y_SPACING,
      ranksep: NODE_X_SPACING,
      // Keep each node in the first column its parents allow. The default
      // ranker slides short branches toward the merge, so a switch wire
      // crosses the whole canvas.
      ranker(graph: dagre.graphlib.Graph) {
        const visiting = new Set<string>();
        const visit = (id: string): number => {
          const label = graph.node(id) as { rank?: number };
          if (label.rank != null && !visiting.has(id)) return label.rank;
          if (visiting.has(id)) return 0;
          visiting.add(id);
          let rank = 0;
          for (const edge of graph.inEdges(id) ?? []) {
            const minlen = Number(graph.edge(edge)?.minlen ?? 1);
            rank = Math.max(rank, visit(edge.v) + minlen);
          }
          visiting.delete(id);
          label.rank = rank;
          return rank;
        };
        for (const id of graph.nodes()) visit(id);
      },
    });
    subgraph.setDefaultEdgeLabel(() => ({}));
    const memberIds = new Set(nodeIds);
    for (const id of graph.nodes()) {
      if (memberIds.has(id)) subgraph.setNode(id, graph.node(id));
    }
    for (const edge of graph.edges()) {
      if (memberIds.has(edge.v) && memberIds.has(edge.w)) {
        subgraph.setEdge(edge.v, edge.w);
      }
    }

    const aiGraphs: Array<{
      graph: dagre.graphlib.Graph;
      parentId: string;
    }> = [];
    const parents = [...subgraph.nodes()].filter((id) =>
      subEdges.some(
        (edge) =>
          edge.source === id &&
          subOnly.has(edge.target) &&
          subgraph.hasNode(edge.target),
      ),
    );
    for (const parentId of parents) {
      const tools: string[] = [];
      const queue = subEdges
        .filter(
          (edge) => edge.source === parentId && subgraph.hasNode(edge.target),
        )
        .map((edge) => edge.target);
      const seen = new Set<string>([parentId]);
      while (queue.length > 0) {
        const id = queue.shift();
        if (!id || seen.has(id) || !subOnly.has(id)) continue;
        seen.add(id);
        tools.push(id);
        for (const edge of subEdges) {
          if (edge.source === id && subgraph.hasNode(edge.target))
            queue.push(edge.target);
        }
      }
      if (tools.length === 0) continue;

      const aiIds = new Set([parentId, ...tools]);
      const aiGraph = new dagre.graphlib.Graph();
      aiGraph.setGraph({
        rankdir: 'TB',
        edgesep: AI_X_SPACING,
        nodesep: AI_X_SPACING,
        ranksep: AI_Y_SPACING,
      });
      aiGraph.setDefaultEdgeLabel(() => ({}));
      for (const id of aiIds) aiGraph.setNode(id, subgraph.node(id));
      for (const edge of subgraph.edges()) {
        if (aiIds.has(edge.v) && aiIds.has(edge.w))
          aiGraph.setEdge(edge.w, edge.v);
      }
      for (const id of tools) subgraph.removeNode(id);
      const rootEdges = subgraph
        .edges()
        .filter((edge) => edge.v === parentId || edge.w === parentId);
      dagre.layout(aiGraph, { disableOptimalOrderHeuristic: true });
      const bounds = graphBounds(aiGraph);
      subgraph.setNode(parentId, {
        width: bounds.width,
        height: bounds.height,
      });
      for (const edge of rootEdges) subgraph.setEdge(edge.v, edge.w);
      aiGraphs.push({ graph: aiGraph, parentId });
    }

    dagre.layout(subgraph, { disableOptimalOrderHeuristic: true });
    return { graph: subgraph, aiGraphs };
  });

  const stack = new dagre.graphlib.Graph();
  stack.setGraph({
    rankdir: 'TB',
    align: 'UL',
    edgesep: SUBGRAPH_SPACING,
    nodesep: SUBGRAPH_SPACING,
    ranksep: SUBGRAPH_SPACING,
  });
  stack.setDefaultEdgeLabel(() => ({}));
  const subgraphBounds = subgraphs.map(({ graph }) => graphBounds(graph));
  subgraphBounds.forEach((bounds, index) => {
    stack.setNode(String(index), {
      width: bounds.width,
      height: bounds.height,
    });
  });
  subgraphs.forEach((_, index) => {
    if (index + 1 < subgraphs.length)
      stack.setEdge(String(index), String(index + 1));
  });
  if (subgraphs.length > 0)
    dagre.layout(stack, { disableOptimalOrderHeuristic: true });

  const placed = new Map<string, Box>();
  subgraphs.forEach(({ graph, aiGraphs }, index) => {
    const stackNode = stack.node(String(index));
    const offsetY = stackNode ? stackNode.y - stackNode.height / 2 : 0;
    const aiParents = new Set(aiGraphs.map((item) => item.parentId));
    for (const id of graph.nodes()) {
      const node = graph.node(id);
      const box: Box = {
        x: node.x - node.width / 2,
        y: node.y + offsetY - node.height / 2,
        width: node.width,
        height: node.height,
      };
      if (!aiParents.has(id)) {
        placed.set(id, box);
        continue;
      }
      const ai = aiGraphs.find((item) => item.parentId === id);
      if (!ai) {
        placed.set(id, box);
        continue;
      }
      const local = graphBounds(ai.graph);
      for (const aiId of ai.graph.nodes()) {
        const aiNode = ai.graph.node(aiId);
        const aiBox = boxFromDagre(aiNode);
        placed.set(aiId, {
          x: box.x + (aiBox.x - local.x),
          y: box.y + (aiBox.y - local.y),
          width: aiBox.width,
          height: aiBox.height,
        });
      }
    }

    for (const ai of aiGraphs) {
      const boxes = ai.graph
        .nodes()
        .map((id) => placed.get(id))
        .filter((box): box is Box => !!box);
      if (boxes.length === 0) continue;
      const cluster = composite(boxes);
      const parentHeight =
        sizes.get(ai.parentId)?.height ?? DEFAULT_SIZE.height;
      const correction = cluster.height / 2 - parentHeight / 2;
      const shifted = { ...cluster, y: cluster.y + correction };
      const hitsNeighbour = [...placed.entries()].some(
        ([id, box]) =>
          !ai.graph.hasNode(id) && intersects(shifted, box, NODE_Y_SPACING),
      );
      if (!hitsNeighbour) {
        for (const id of ai.graph.nodes()) {
          const box = placed.get(id);
          if (box) placed.set(id, { ...box, y: box.y + correction });
        }
      }
    }
  });

  const outgoing = new Map<string, string[]>();
  const incomingByTarget = new Map<string, string[]>();
  for (const edge of mainEdges) {
    if (!placed.has(edge.source) || !placed.has(edge.target)) continue;
    outgoing.set(edge.source, [
      ...(outgoing.get(edge.source) ?? []),
      edge.target,
    ]);
    incomingByTarget.set(edge.target, [
      ...(incomingByTarget.get(edge.target) ?? []),
      edge.source,
    ]);
  }
  const ordered = [...placed.keys()].sort(
    (a, b) => (placed.get(a)?.x ?? 0) - (placed.get(b)?.x ?? 0),
  );
  for (const id of ordered) {
    if (subOnly.has(id)) continue;
    const sources = incomingByTarget.get(id) ?? [];
    if (sources.length !== 1) continue;
    const parent = sources[0];
    if ((outgoing.get(parent) ?? []).length !== 1) continue;
    const parentBox = placed.get(parent);
    const box = placed.get(id);
    if (!parentBox || !box) continue;
    const dy = parentBox.y + parentBox.height / 2 - (box.y + box.height / 2);
    if (Math.abs(dy) < 0.5) continue;
    if (toolIds(subEdges, id, placed).length > 0) {
      shiftWithTools(placed, subEdges, id, 0, dy);
    } else {
      placed.set(id, { ...box, y: box.y + dy });
    }
  }

  separateOutputBands(placed, mainEdges, subEdges, handleY, NODE_Y_SPACING);
  pullMergeInputs(placed, mainEdges, subEdges);

  return placed;
}

function toolIds(subEdges: Edge[], root: string, placed: Map<string, Box>) {
  const ids: string[] = [];
  const queue = [root];
  const seen = new Set<string>([root]);
  while (queue.length > 0) {
    const id = queue.shift();
    if (!id) continue;
    for (const edge of subEdges) {
      if (edge.source !== id || !SUB_HANDLES.has(edge.sourceHandle ?? ''))
        continue;
      if (seen.has(edge.target) || !placed.has(edge.target)) continue;
      seen.add(edge.target);
      ids.push(edge.target);
      queue.push(edge.target);
    }
  }
  return ids;
}

function overlaps(a: Box, b: Box) {
  return (
    a.x < b.x + b.width + 8 &&
    a.x + a.width + 8 > b.x &&
    a.y < b.y + b.height + 8 &&
    a.y + a.height + 8 > b.y
  );
}

function shiftWithTools(
  placed: Map<string, Box>,
  subEdges: Edge[],
  id: string,
  dx: number,
  dy: number,
) {
  const box = placed.get(id);
  if (!box || (dx === 0 && dy === 0)) return false;
  const ids = [id, ...toolIds(subEdges, id, placed)];
  const moving = new Set(ids);
  const next = ids.flatMap((nodeId) => {
    const current = placed.get(nodeId);
    return current
      ? [
          [
            nodeId,
            { ...current, x: current.x + dx, y: current.y + dy },
          ] as const,
        ]
      : [];
  });
  const hits = next.some(([, moved]) =>
    [...placed.entries()].some(
      ([otherId, other]) => !moving.has(otherId) && overlaps(moved, other),
    ),
  );
  if (hits) return false;
  for (const [nodeId, moved] of next) placed.set(nodeId, moved);
  return true;
}

function pullMergeInputs(
  placed: Map<string, Box>,
  mainEdges: FlowEdge[],
  subEdges: Edge[],
) {
  const incoming = new Map<string, string[]>();
  const outgoing = new Map<string, string[]>();
  for (const edge of mainEdges) {
    if (!placed.has(edge.source) || !placed.has(edge.target)) continue;
    incoming.set(edge.target, [
      ...(incoming.get(edge.target) ?? []),
      edge.source,
    ]);
    outgoing.set(edge.source, [
      ...(outgoing.get(edge.source) ?? []),
      edge.target,
    ]);
  }
  for (const [target, sources] of incoming) {
    if (sources.length < 2) continue;
    const targetBox = placed.get(target);
    if (!targetBox) continue;
    for (const source of sources) {
      if ((outgoing.get(source) ?? []).length !== 1) continue;
      const box = placed.get(source);
      if (!box) continue;
      const newX = targetBox.x - NODE_X_SPACING - box.width;
      if (newX <= box.x + 8) continue;
      shiftWithTools(placed, subEdges, source, newX - box.x, 0);
    }
  }
}

function separateOutputBands(
  placed: Map<string, Box>,
  mainEdges: FlowEdge[],
  subEdges: Edge[],
  handleY: HandleY,
  gap: number,
) {
  const children = new Map<string, FlowEdge[]>();
  const parents = new Map<string, string[]>();
  for (const edge of mainEdges) {
    if (!placed.has(edge.source) || !placed.has(edge.target)) continue;
    const outs = children.get(edge.source) ?? [];
    outs.push(edge);
    children.set(edge.source, outs);
    const ins = parents.get(edge.target) ?? [];
    ins.push(edge.source);
    parents.set(edge.target, ins);
  }
  const tools = new Map<string, string[]>();
  for (const edge of subEdges) {
    if (!placed.has(edge.source) || !placed.has(edge.target)) continue;
    const list = tools.get(edge.source) ?? [];
    list.push(edge.target);
    tools.set(edge.source, list);
  }

  const depth = new Map<string, number>();
  const depthOf = (id: string, stack: Set<string>): number => {
    const known = depth.get(id);
    if (known !== undefined) return known;
    if (stack.has(id)) return 0;
    stack.add(id);
    let best = 0;
    for (const parent of parents.get(id) ?? []) {
      best = Math.max(best, depthOf(parent, stack) + 1);
    }
    stack.delete(id);
    depth.set(id, best);
    return best;
  };
  for (const id of placed.keys()) depthOf(id, new Set());

  const switches = [...children.keys()]
    .filter((id) => (children.get(id) ?? []).length >= 2)
    .sort((a, b) => (depth.get(b) ?? 0) - (depth.get(a) ?? 0));

  const exclusive = (start: string): string[] => {
    const ids: string[] = [];
    const queue = [start];
    const seen = new Set<string>();
    while (queue.length > 0) {
      const id = queue.shift();
      if (!id || seen.has(id) || !placed.has(id)) continue;
      seen.add(id);
      ids.push(id);
      for (const edge of children.get(id) ?? []) {
        if ((parents.get(edge.target) ?? []).length === 1)
          queue.push(edge.target);
      }
      for (const tool of tools.get(id) ?? []) queue.push(tool);
    }
    return ids;
  };

  const claimed = new Set<string>();
  for (const switchId of switches) {
    const switchBox = placed.get(switchId);
    if (!switchBox) continue;
    const outs = [...(children.get(switchId) ?? [])].sort(
      (a, b) =>
        handleY(switchId, a.sourceHandle) - handleY(switchId, b.sourceHandle),
    );
    const bands = outs.map((edge) => {
      const ids = exclusive(edge.target).filter((id) => !claimed.has(id));
      let top = Infinity;
      let bottom = -Infinity;
      for (const id of ids) {
        const box = placed.get(id);
        if (!box) continue;
        top = Math.min(top, box.y);
        bottom = Math.max(bottom, box.y + box.height);
      }
      return { ids, top, height: Math.max(bottom - top, 1) };
    }).filter((band) => band.ids.length > 0);
    const total =
      bands.reduce((sum, band) => sum + band.height, 0) +
      gap * Math.max(bands.length - 1, 0);
    let cursor = switchBox.y + switchBox.height / 2 - total / 2;
    const moved = new Set<string>();
    for (const band of bands) {
      const dy = cursor - band.top;
      for (const id of band.ids) {
        if (moved.has(id)) continue;
        moved.add(id);
        const box = placed.get(id);
        if (!box) continue;
        placed.set(id, { ...box, y: box.y + dy });
      }
      cursor += band.height + gap;
    }
    for (const id of moved) claimed.add(id);
  }
}

export function autoLayout<T extends Node>(
  nodes: T[],
  edges: Edge[],
  handleY: HandleY = () => 0,
): T[] {
  const layoutable = nodes.filter((node) => !ignored(node));
  const sizes = new Map(layoutable.map((node) => [node.id, sizeOf(node)]));
  const boxes = new Map<string, Box>();
  const resized = new Map<string, Size>();

  const scope = (parentId?: string) => {
    const level = layoutable.filter((node) =>
      parentId ? node.parentId === parentId : !node.parentId,
    );
    if (level.length === 0) return;
    for (const node of level) {
      if (!layoutable.some((child) => child.parentId === node.id)) continue;
      scope(node.id);
      const children = layoutable.filter((child) => child.parentId === node.id);
      const inner = composite(
        children
          .map((child) => boxes.get(child.id))
          .filter((box): box is Box => !!box),
      );
      const size = {
        width: Math.max(
          inner.width + GROUP_PADDING.left + GROUP_PADDING.right,
          320,
        ),
        height: Math.max(
          inner.height + GROUP_PADDING.top + GROUP_PADDING.bottom,
          180,
        ),
      };
      sizes.set(node.id, size);
      resized.set(node.id, size);
      const dx = GROUP_PADDING.left - inner.x;
      const dy = GROUP_PADDING.top - inner.y;
      for (const child of children) {
        const box = boxes.get(child.id);
        if (!box) continue;
        boxes.set(child.id, { ...box, x: box.x + dx, y: box.y + dy });
      }
    }

    const placed = placeWithDagre(level, edges, sizes, handleY);
    const before = composite(
      level.map((node) => {
        const size = sizeOf(node);
        const origin = topLeft(node, size);
        return { ...origin, ...size };
      }),
    );
    const after = composite([...placed.values()]);
    const dx = before.x - after.x;
    const dy = before.y - after.y;
    for (const [id, box] of placed) {
      const width = sizes.get(id)?.width ?? box.width;
      const height = sizes.get(id)?.height ?? box.height;
      const left = box.x + dx;
      const top = box.y + dy;
      const centerX = snap(left + width / 2);
      const centerY = snap(top + height / 2);
      boxes.set(id, {
        x: centerX - width / 2,
        y: centerY - height / 2,
        width,
        height,
      });
    }
  };

  if (layoutable.length > 0) scope(undefined);

  return nodes.map((node) => {
    const box = boxes.get(node.id);
    if (!box) return node;
    const size = resized.get(node.id);
    const position = { x: box.x + box.width / 2, y: box.y };
    if (!size) return { ...node, position };
    return {
      ...node,
      position,
      width: size.width,
      height: size.height,
      measured: { ...node.measured, width: size.width, height: size.height },
      style: { ...node.style, width: size.width, height: size.height },
    };
  });
}
