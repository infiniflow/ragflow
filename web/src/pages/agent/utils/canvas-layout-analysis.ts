/**
 * Workflow semantics for the canvas layout.
 *
 * ELK layered (left to right) still places the nodes. This module tells it
 * which order to prefer, then keeps each switch output in its own horizontal
 * lane so branches do not sit on top of each other. Edge curves stay in
 * React Flow; nothing here asks ELK for an orthogonal route.
 */

const ATTACHMENT = new Set(['tool', 'agentBottom']);

type HandleLike = { id?: string | null; type?: string; y?: number };

type NodeLike = {
  id: string;
  position: { x: number; y: number };
  handles?: HandleLike[];
  data?: {
    form?: {
      items?: Array<{ uuid?: string } | null>;
      conditions?: unknown[];
    };
  };
};

type EdgeLike = {
  source: string;
  target: string;
  sourceHandle?: string | null;
};

type Box = { x: number; y: number; width: number; height: number };

export type FlowAnalysis = {
  depth: Map<string, number>;
  branchOf: Map<string, { switchId: string; index: number }>;
  merges: Set<string>;
  /** Shallowest switch first, so an outer branch is claimed before an inner one. */
  switches: string[];
  /** Distinct measured output order for every switch, even when it owns no lane. */
  outputOrder: Map<string, string[]>;
};

function measuredSourceRank(
  node: NodeLike | undefined,
  sourceHandle: string,
): number | undefined {
  const sources = (node?.handles ?? []).filter(
    (handle) => handle.type !== 'target',
  );
  if (sources.length === 0) return undefined;
  const ordered = [...sources].sort(
    (a, b) =>
      (a.y ?? 0) - (b.y ?? 0) ||
      String(a.id ?? '').localeCompare(String(b.id ?? '')),
  );
  const index = ordered.findIndex(
    (handle) => (handle.id || 'start') === sourceHandle,
  );
  return index >= 0 ? index : undefined;
}

function handleRank(node: NodeLike | undefined, sourceHandle?: string | null) {
  if (!sourceHandle) return 0;
  const measured = measuredSourceRank(node, sourceHandle);
  if (measured !== undefined) return measured;
  const items = node?.data?.form?.items;
  if (Array.isArray(items)) {
    const index = items.findIndex(
      (item) => item != null && item.uuid === sourceHandle,
    );
    if (index >= 0) return index;
    if (sourceHandle === 'escalate') return items.length;
  }
  const conditions = node?.data?.form?.conditions;
  if (Array.isArray(conditions)) {
    if (sourceHandle === 'end_cpn_ids') return conditions.length;
    const match = /^Case (\d+)$/.exec(sourceHandle);
    if (match) return Number(match[1]) - 1;
  }
  if (sourceHandle === 'start') return 0;
  if (sourceHandle === 'agentException') return 1;
  return 0;
}

function isFlowEdge(edge: EdgeLike): boolean {
  return (
    edge.source !== edge.target && !ATTACHMENT.has(edge.sourceHandle ?? '')
  );
}

export function analyzeFlow(
  nodes: NodeLike[],
  edges: EdgeLike[],
): FlowAnalysis {
  const flow = edges.filter(isFlowEdge);
  const outgoing = new Map<string, EdgeLike[]>();
  const incoming = new Map<string, EdgeLike[]>();
  for (const node of nodes) {
    outgoing.set(node.id, []);
    incoming.set(node.id, []);
  }
  for (const edge of flow) {
    outgoing.get(edge.source)?.push(edge);
    incoming.get(edge.target)?.push(edge);
  }

  const depth = new Map<string, number>();
  const visiting = new Set<string>();
  const visit = (id: string): number => {
    const known = depth.get(id);
    if (known !== undefined && !visiting.has(id)) return known;
    if (visiting.has(id)) return 0;
    visiting.add(id);
    let best = 0;
    for (const edge of incoming.get(id) ?? []) {
      best = Math.max(best, visit(edge.source) + 1);
    }
    visiting.delete(id);
    depth.set(id, best);
    return best;
  };
  for (const node of nodes) visit(node.id);

  const switches = nodes
    .filter((node) => (outgoing.get(node.id) ?? []).length >= 2)
    .sort(
      (a, b) =>
        (depth.get(a.id) ?? 0) - (depth.get(b.id) ?? 0) ||
        a.position.y - b.position.y ||
        a.id.localeCompare(b.id),
    )
    .map((node) => node.id);

  const branchOf = new Map<string, { switchId: string; index: number }>();
  const merges = new Set<string>();
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const outputOrder = new Map<string, string[]>();
  const byHandleOrder = (switchId: string) =>
    [...(outgoing.get(switchId) ?? [])].sort((a, b) => {
      const rank =
        handleRank(byId.get(switchId), a.sourceHandle) -
        handleRank(byId.get(switchId), b.sourceHandle);
      if (rank !== 0) return rank;
      return (
        (byId.get(a.target)?.position.y ?? 0) -
        (byId.get(b.target)?.position.y ?? 0)
      );
    });
  const hasDistinctOutputOrder = (id: string) => {
    const ranks = byHandleOrder(id).map((edge) =>
      handleRank(byId.get(id), edge.sourceHandle),
    );
    return new Set(ranks).size > 1;
  };

  for (const switchId of switches) {
    outputOrder.set(
      switchId,
      byHandleOrder(switchId).map((edge) => edge.target),
    );
  }

  for (const switchId of switches) {
    const outs = byHandleOrder(switchId);
    outs.forEach((edge, index) => {
      if (edge.target === switchId || branchOf.has(edge.target)) return;
      // One handle wired to several cards has no order of its own, even when
      // another handle on the same switch does. A deeper switch that reaches
      // the same card on a distinct output owns that lane.
      const sameHandle =
        (outgoing.get(switchId) ?? []).filter(
          (candidate) =>
            (candidate.sourceHandle ?? '') === (edge.sourceHandle ?? ''),
        ).length > 1;
      if (sameHandle || !hasDistinctOutputOrder(switchId)) {
        const myDepth = depth.get(switchId) ?? 0;
        const deeperOwns = switches.some((other) => {
          if (other === switchId) return false;
          const otherDepth = depth.get(other) ?? 0;
          if (otherDepth < myDepth) return false;
          if (
            otherDepth === myDepth &&
            (hasDistinctOutputOrder(switchId) || !hasDistinctOutputOrder(other))
          ) {
            return false;
          }
          if (!hasDistinctOutputOrder(other)) return false;
          return byHandleOrder(other).some(
            (candidate) => candidate.target === edge.target,
          );
        });
        if (deeperOwns) return;
      }
      branchOf.set(edge.target, { switchId, index });
      const queue = [edge.target];
      const seen = new Set<string>();
      while (queue.length > 0) {
        const id = queue.shift();
        if (!id || seen.has(id)) continue;
        seen.add(id);
        const nextEdges = outgoing.get(id) ?? [];
        if (nextEdges.length >= 2) continue;
        for (const next of nextEdges) {
          if (branchOf.has(next.target)) continue;
          const preds = incoming.get(next.target) ?? [];
          const inBranch = preds.every((pred) => {
            const branch = branchOf.get(pred.source);
            return branch?.switchId === switchId && branch.index === index;
          });
          if (!inBranch) {
            merges.add(next.target);
            continue;
          }
          branchOf.set(next.target, { switchId, index });
          queue.push(next.target);
        }
      }
    });
  }

  return { depth, branchOf, merges, switches, outputOrder };
}

function branchPath(
  id: string,
  analysis: FlowAnalysis,
): Array<{ switchId: string; index: number }> {
  const path: Array<{ switchId: string; index: number }> = [];
  let current = id;
  const seen = new Set<string>();
  while (!seen.has(current)) {
    seen.add(current);
    const branch = analysis.branchOf.get(current);
    if (!branch) break;
    path.push(branch);
    current = branch.switchId;
  }
  return path;
}

/** Stable left-to-right order: depth, then branch index, then the user's Y. */
export function modelOrder(
  nodes: NodeLike[],
  analysis: FlowAnalysis,
): string[] {
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const sortedByOutput = (switchId: string): string[] => {
    const recorded = analysis.outputOrder.get(switchId);
    if (recorded) return recorded;
    return switchId ? [] : [];
  };
  const outputRankIn = (viewer: string, target: string): number | undefined => {
    const inside = branchPath(viewer, analysis).some(
      (entry) => entry.switchId === target,
    );
    const viewerBranch = analysis.branchOf.get(viewer);
    const insideViewer =
      viewerBranch?.switchId === target ||
      branchPath(viewerBranch?.switchId ?? '', analysis).some(
        (entry) => entry.switchId === target,
      );
    if (!inside && !insideViewer) return undefined;
    const order = sortedByOutput(target);
    const rank = order.indexOf(viewer);
    return rank >= 0 ? rank : undefined;
  };
  const innerKey = (id: string, sharedSwitch?: string): number[] => {
    const path = branchPath(id, analysis);
    const deeper = path.filter((entry) => entry.switchId !== sharedSwitch);
    for (const entry of deeper) {
      const order = sortedByOutput(entry.switchId);
      const direct = order.indexOf(id);
      if (direct >= 0) return [direct];
      const rank = outputRankIn(id, entry.switchId);
      if (rank !== undefined) return [rank];
    }
    if (sharedSwitch) {
      const rank = outputRankIn(id, sharedSwitch);
      if (rank !== undefined) return [rank];
    }
    for (const entry of path) {
      const rank = outputRankIn(id, entry.switchId);
      if (rank !== undefined) return [rank];
      const order = sortedByOutput(entry.switchId);
      const direct = order.indexOf(id);
      if (direct >= 0) return [direct];
    }
    return [];
  };
  return [...nodes]
    .sort((a, b) => {
      const depthDelta =
        (analysis.depth.get(a.id) ?? 0) - (analysis.depth.get(b.id) ?? 0);
      if (depthDelta !== 0) return depthDelta;
      const branchA = analysis.branchOf.get(a.id);
      const branchB = analysis.branchOf.get(b.id);
      if (branchA && branchB && branchA.switchId === branchB.switchId) {
        const orderA = sortedByOutput(branchA.switchId);
        const orderB = sortedByOutput(branchB.switchId);
        const rankA = orderA.indexOf(a.id);
        const rankB = orderB.indexOf(b.id);
        if (rankA >= 0 && rankB >= 0 && rankA !== rankB) {
          return rankA - rankB;
        }
        const ka = innerKey(a.id, branchA.switchId);
        const kb = innerKey(b.id, branchB.switchId);
        const width = Math.max(ka.length, kb.length);
        for (let i = 0; i < width; i += 1) {
          const va = ka[i];
          const vb = kb[i];
          if (va === undefined) return 1;
          if (vb === undefined) return -1;
          if (va !== vb) return va - vb;
        }
        if (branchA.index !== branchB.index) {
          return branchA.index - branchB.index;
        }
      } else if (branchA && branchB && branchA.switchId !== branchB.switchId) {
        const shared = branchPath(a.id, analysis).find((entry) =>
          branchPath(b.id, analysis).some(
            (other) => other.switchId === entry.switchId,
          ),
        );
        if (shared) {
          const ka = innerKey(a.id, shared.switchId);
          const kb = innerKey(b.id, shared.switchId);
          if (ka.length > 0 && kb.length > 0 && ka[0] !== kb[0]) {
            return ka[0] - kb[0];
          }
        }
        const da = analysis.depth.get(branchA.switchId) ?? 0;
        const db = analysis.depth.get(branchB.switchId) ?? 0;
        if (da !== db) return db - da;
        const ya = byId.get(branchA.switchId)?.position.y ?? 0;
        const yb = byId.get(branchB.switchId)?.position.y ?? 0;
        if (ya !== yb) return ya - yb;
      } else if (branchA && !branchB) {
        return -1;
      } else if (!branchA && branchB) {
        return 1;
      }
      if (a.position.y !== b.position.y) return a.position.y - b.position.y;
      return a.id.localeCompare(b.id);
    })
    .map((node) => node.id);
}

function shiftBranchTree(
  rootId: string,
  dy: number,
  boxes: Map<string, Box>,
  analysis: FlowAnalysis,
  seen: Set<string>,
) {
  if (Math.abs(dy) < 0.5) return;
  seen.add(rootId);
  for (const [id, branch] of analysis.branchOf) {
    if (branch.switchId !== rootId || seen.has(id)) continue;
    const box = boxes.get(id);
    if (!box) continue;
    seen.add(id);
    boxes.set(id, { ...box, y: box.y + dy });
    shiftBranchTree(id, dy, boxes, analysis, seen);
  }
}

/**
 * Nodes that share one switch output sit on one horizontal lane.
 * Lanes follow handle order and stay a `gap` apart. Nested branches move
 * with their switch so an inner row is not torn off its parent.
 */
export function separateSwitchLanes(
  boxes: Map<string, Box>,
  nodes: NodeLike[],
  edges: EdgeLike[],
  gap: number,
): void {
  const analysis = analyzeFlow(nodes, edges);
  const bySwitch = new Map<string, Map<number, string[]>>();
  for (const [id, branch] of analysis.branchOf) {
    if (!boxes.has(id)) continue;
    const lanes = bySwitch.get(branch.switchId) ?? new Map();
    const members = lanes.get(branch.index) ?? [];
    members.push(id);
    lanes.set(branch.index, members);
    bySwitch.set(branch.switchId, lanes);
  }

  const extentOf = (
    id: string,
    seen: Set<string>,
  ): { top: number; bottom: number } | null => {
    if (seen.has(id)) return null;
    seen.add(id);
    const box = boxes.get(id);
    if (!box) return null;
    let top = box.y;
    let bottom = box.y + box.height;
    for (const [childId, branch] of analysis.branchOf) {
      if (branch.switchId !== id) continue;
      const child = extentOf(childId, seen);
      if (!child) continue;
      top = Math.min(top, child.top);
      bottom = Math.max(bottom, child.bottom);
    }
    return { top, bottom };
  };

  const deepestFirst = [...analysis.switches].sort(
    (a, b) => (analysis.depth.get(b) ?? 0) - (analysis.depth.get(a) ?? 0),
  );
  for (const switchId of deepestFirst) {
    const lanes = bySwitch.get(switchId);
    const switchBox = boxes.get(switchId);
    if (!lanes || lanes.size === 0 || !switchBox) continue;
    const indexes = [...lanes.keys()].sort((a, b) => a - b);
    const heights = indexes.map((index) =>
      Math.max(
        ...(lanes.get(index) ?? []).map((id) => {
          const span = extentOf(id, new Set());
          return span ? span.bottom - span.top : (boxes.get(id)?.height ?? 0);
        }),
        1,
      ),
    );
    const total =
      heights.reduce((sum, height) => sum + height, 0) +
      gap * Math.max(indexes.length - 1, 0);
    let cursor = switchBox.y + switchBox.height / 2 - total / 2;
    indexes.forEach((index, laneIndex) => {
      const ids = lanes.get(index) ?? [];
      const height = heights[laneIndex] ?? 1;
      const center = cursor + height / 2;
      for (const id of ids) {
        const box = boxes.get(id);
        if (!box) continue;
        const y = center - box.height / 2;
        const dy = y - box.y;
        boxes.set(id, { ...box, y });
        shiftBranchTree(id, dy, boxes, analysis, new Set([id]));
      }
      cursor += height + gap;
    });
  }

  placeMerges(boxes, edges, analysis);
}

function placeMerges(
  boxes: Map<string, Box>,
  edges: EdgeLike[],
  analysis: FlowAnalysis,
) {
  for (const id of analysis.merges) {
    if (analysis.branchOf.has(id)) continue;
    const box = boxes.get(id);
    if (!box) continue;
    const preds = edges.filter(
      (edge) =>
        edge.target === id && isFlowEdge(edge) && boxes.has(edge.source),
    );
    if (preds.length < 2) continue;
    const mid =
      preds.reduce((sum, edge) => {
        const pred = boxes.get(edge.source)!;
        return sum + pred.y + pred.height / 2;
      }, 0) / preds.length;
    const y = mid - box.height / 2;
    const dy = y - box.y;
    boxes.set(id, { ...box, y });
    shiftBranchTree(id, dy, boxes, analysis, new Set([id]));
  }
}

/** A single-successor chain stays on one row. Fan-out is left to the lanes. */
export function straightenChains(
  boxes: Map<string, Box>,
  nodes: NodeLike[],
  edges: EdgeLike[],
): void {
  const flow = edges.filter(isFlowEdge);
  const outgoing = new Map<string, EdgeLike[]>();
  const incoming = new Map<string, EdgeLike[]>();
  for (const id of boxes.keys()) {
    outgoing.set(id, []);
    incoming.set(id, []);
  }
  for (const edge of flow) {
    outgoing.get(edge.source)?.push(edge);
    incoming.get(edge.target)?.push(edge);
  }
  const analysis = analyzeFlow(nodes, edges);
  const ordered = [...boxes.keys()].sort(
    (a, b) => (analysis.depth.get(a) ?? 0) - (analysis.depth.get(b) ?? 0),
  );
  for (const id of ordered) {
    const preds = incoming.get(id) ?? [];
    if (preds.length !== 1) continue;
    const predId = preds[0].source;
    if ((outgoing.get(predId) ?? []).length !== 1) continue;
    const pred = boxes.get(predId);
    const box = boxes.get(id);
    if (!pred || !box) continue;
    const y = pred.y + pred.height / 2 - box.height / 2;
    boxes.set(id, { ...box, y });
  }
}

export type LayoutQuality = {
  nodeOverlaps: number;
  edgeCrossings: number;
  edgeNodeHits: number;
  backwardEdges: number;
};

function center(box: Box, side: 'left' | 'right') {
  return {
    x: side === 'right' ? box.x + box.width : box.x,
    y: box.y + box.height / 2,
  };
}

function segmentsCross(
  a1: { x: number; y: number },
  a2: { x: number; y: number },
  b1: { x: number; y: number },
  b2: { x: number; y: number },
): boolean {
  const direction = (
    p: { x: number; y: number },
    q: { x: number; y: number },
    r: { x: number; y: number },
  ) => (q.x - p.x) * (r.y - p.y) - (q.y - p.y) * (r.x - p.x);
  const d1 = direction(a1, a2, b1);
  const d2 = direction(a1, a2, b2);
  const d3 = direction(b1, b2, a1);
  const d4 = direction(b1, b2, a2);
  return d1 * d2 < 0 && d3 * d4 < 0;
}

function bezierPoint(
  source: { x: number; y: number },
  target: { x: number; y: number },
  t: number,
) {
  const dx = Math.abs(target.x - source.x);
  const c1x = source.x + dx * 0.25;
  const c2x = target.x - dx * 0.25;
  const u = 1 - t;
  return {
    x:
      u * u * u * source.x +
      3 * u * u * t * c1x +
      3 * u * t * t * c2x +
      t * t * t * target.x,
    y:
      u * u * u * source.y +
      3 * u * u * t * source.y +
      3 * u * t * t * target.y +
      t * t * t * target.y,
  };
}

function pointInBox(point: { x: number; y: number }, box: Box, inset: number) {
  return (
    point.x > box.x + inset &&
    point.x < box.x + box.width - inset &&
    point.y > box.y + inset &&
    point.y < box.y + box.height - inset
  );
}

export function measureLayoutQuality(
  boxes: Map<string, Box>,
  edges: EdgeLike[],
): LayoutQuality {
  const ids = [...boxes.keys()];
  let nodeOverlaps = 0;
  for (let i = 0; i < ids.length; i += 1) {
    for (let j = i + 1; j < ids.length; j += 1) {
      const a = boxes.get(ids[i]);
      const b = boxes.get(ids[j]);
      if (!a || !b) continue;
      const overlaps =
        a.x < b.x + b.width &&
        b.x < a.x + a.width &&
        a.y < b.y + b.height &&
        b.y < a.y + a.height;
      if (overlaps) nodeOverlaps += 1;
    }
  }

  const flow = edges.filter(
    (edge) =>
      isFlowEdge(edge) && boxes.has(edge.source) && boxes.has(edge.target),
  );
  let edgeCrossings = 0;
  let edgeNodeHits = 0;
  for (let i = 0; i < flow.length; i += 1) {
    const first = flow[i];
    const a = boxes.get(first.source);
    const b = boxes.get(first.target);
    if (!a || !b) continue;
    const from = center(a, 'right');
    const to = center(b, 'left');
    for (const id of ids) {
      if (id === first.source || id === first.target) continue;
      const box = boxes.get(id);
      if (!box) continue;
      for (const t of [0.35, 0.5, 0.65]) {
        if (pointInBox(bezierPoint(from, to, t), box, 4)) {
          edgeNodeHits += 1;
          break;
        }
      }
    }
    for (let j = i + 1; j < flow.length; j += 1) {
      const second = flow[j];
      if (
        first.source === second.source ||
        first.source === second.target ||
        first.target === second.source ||
        first.target === second.target
      ) {
        continue;
      }
      const c = boxes.get(second.source);
      const d = boxes.get(second.target);
      if (!c || !d) continue;
      if (segmentsCross(from, to, center(c, 'right'), center(d, 'left'))) {
        edgeCrossings += 1;
      }
    }
  }

  let backwardEdges = 0;
  for (const edge of flow) {
    const source = boxes.get(edge.source);
    const target = boxes.get(edge.target);
    if (source && target && target.x + target.width <= source.x + 1) {
      backwardEdges += 1;
    }
  }

  return { nodeOverlaps, edgeCrossings, edgeNodeHits, backwardEdges };
}
