import { getBezierPath, Position } from '@xyflow/react';

/**
 * A tidy layout still draws one curve from handle to handle. That curve cuts
 * through every card that sits between a source and a target on different
 * rows. When the curve would meet a card, the edge bends through the gaps
 * instead. A clear curve stays a curve.
 */

const Clearance = 10;
const CornerRadius = 8;
const OutsidePad = 28;
const LaneGap = 10;
const HitEps = 0.05;

type Point = { x: number; y: number };
type Box = { left: number; top: number; right: number; bottom: number };
type Side = Position;

export type ClearanceNode = {
  id: string;
  parentId?: string;
  position: { x: number; y: number };
  width?: number | null;
  height?: number | null;
  measured?: { width?: number | null; height?: number | null } | null;
  style?: { width?: number | string; height?: number | string };
};

type PathArgs = {
  sourceX: number;
  sourceY: number;
  targetX: number;
  targetY: number;
  sourcePosition: Side;
  targetPosition: Side;
  sourceId: string;
  targetId: string;
  nodes: readonly ClearanceNode[];
  edgeId?: string;
  edges?: readonly ClearanceEdge[];
};

export type ClearanceEdge = {
  id: string;
  source: string;
  target: string;
  sourceHandle?: string | null;
  sourceX?: number;
  sourceY?: number;
  targetX?: number;
  targetY?: number;
  sourcePosition?: Side;
  targetPosition?: Side;
};

function positive(value: number | null | undefined): number | undefined {
  if (typeof value === 'number' && Number.isFinite(value) && value > 0) {
    return value;
  }
  return undefined;
}

function styleNumber(value: number | string | undefined): number | undefined {
  if (typeof value === 'number') return positive(value);
  if (typeof value !== 'string') return undefined;
  const parsed = Number.parseFloat(value);
  return positive(parsed);
}

function nodeSize(node: ClearanceNode): { width: number; height: number } {
  return {
    width:
      positive(node.measured?.width) ??
      positive(node.width) ??
      styleNumber(node.style?.width) ??
      200,
    height:
      positive(node.measured?.height) ??
      positive(node.height) ??
      styleNumber(node.style?.height) ??
      100,
  };
}

function absoluteTopLeft(
  node: ClearanceNode,
  byId: Map<string, ClearanceNode>,
  seen = new Set<string>(),
): { left: number; top: number } {
  const size = nodeSize(node);
  const localLeft = node.position.x - size.width / 2;
  const localTop = node.position.y;
  const parentId = node.parentId;
  if (!parentId || seen.has(node.id)) return { left: localLeft, top: localTop };
  const parent = byId.get(parentId);
  if (!parent) return { left: localLeft, top: localTop };
  seen.add(node.id);
  const base = absoluteTopLeft(parent, byId, seen);
  return { left: base.left + localLeft, top: base.top + localTop };
}

function ancestorIds(
  nodeId: string,
  byId: Map<string, ClearanceNode>,
): Set<string> {
  const ids = new Set<string>();
  const seen = new Set<string>();
  let current = byId.get(nodeId);
  while (current?.parentId && !seen.has(current.id)) {
    seen.add(current.id);
    ids.add(current.parentId);
    current = byId.get(current.parentId);
  }
  return ids;
}

function nodeBox(
  node: ClearanceNode,
  byId: Map<string, ClearanceNode>,
  pad: number,
): Box {
  const size = nodeSize(node);
  const origin = absoluteTopLeft(node, byId);
  return {
    left: origin.left - pad,
    top: origin.top - pad,
    right: origin.left + size.width + pad,
    bottom: origin.top + size.height + pad,
  };
}

function cardBoxes(
  nodes: readonly ClearanceNode[],
  sourceId: string,
  targetId: string,
): Box[] {
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const skip = ancestorIds(sourceId, byId);
  for (const id of ancestorIds(targetId, byId)) skip.add(id);
  skip.add(sourceId);
  skip.add(targetId);
  const boxes: Box[] = [];
  for (const node of nodes) {
    if (skip.has(node.id)) continue;
    boxes.push(nodeBox(node, byId, Clearance));
  }
  return boxes;
}

function endpointBoxes(
  nodes: readonly ClearanceNode[],
  sourceId: string,
  targetId: string,
): Box[] {
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const boxes: Box[] = [];
  const source = byId.get(sourceId);
  const target = byId.get(targetId);
  if (source) boxes.push(nodeBox(source, byId, Clearance));
  if (target && targetId !== sourceId) {
    boxes.push(nodeBox(target, byId, Clearance));
  }
  return boxes;
}

function outward(point: Point, position: Side, distance: number): Point {
  switch (position) {
    case Position.Left:
      return { x: point.x - distance, y: point.y };
    case Position.Right:
      return { x: point.x + distance, y: point.y };
    case Position.Top:
      return { x: point.x, y: point.y - distance };
    case Position.Bottom:
    default:
      return { x: point.x, y: point.y + distance };
  }
}

function controlOffset(distance: number): number {
  if (distance >= 0) return 0.5 * distance;
  return 0.25 * 25 * Math.sqrt(-distance);
}

function controlPoint(
  position: Side,
  x1: number,
  y1: number,
  x2: number,
  y2: number,
): Point {
  switch (position) {
    case Position.Left:
      return { x: x1 - controlOffset(x1 - x2), y: y1 };
    case Position.Right:
      return { x: x1 + controlOffset(x2 - x1), y: y1 };
    case Position.Top:
      return { x: x1, y: y1 - controlOffset(y1 - y2) };
    case Position.Bottom:
    default:
      return { x: x1, y: y1 + controlOffset(y2 - y1) };
  }
}

function splitCubic(
  p0: Point,
  p1: Point,
  p2: Point,
  p3: Point,
): [Point, Point, Point, Point, Point, Point, Point] {
  const mid = (a: Point, b: Point): Point => ({
    x: (a.x + b.x) / 2,
    y: (a.y + b.y) / 2,
  });
  const p01 = mid(p0, p1);
  const p12 = mid(p1, p2);
  const p23 = mid(p2, p3);
  const p012 = mid(p01, p12);
  const p123 = mid(p12, p23);
  const p0123 = mid(p012, p123);
  return [p0, p01, p012, p0123, p123, p23, p3];
}

function curveOffChord(p0: Point, p1: Point, p2: Point, p3: Point): number {
  const dx = p3.x - p0.x;
  const dy = p3.y - p0.y;
  const length = Math.hypot(dx, dy) || 1;
  const distance = (point: Point) =>
    Math.abs(dy * point.x - dx * point.y + p3.x * p0.y - p3.y * p0.x) / length;
  return Math.max(distance(p1), distance(p2));
}

function segmentHits(a: Point, b: Point, obstacles: readonly Box[]): boolean {
  const dx = b.x - a.x;
  const dy = b.y - a.y;
  for (const box of obstacles) {
    const left = box.left + HitEps;
    const right = box.right - HitEps;
    const top = box.top + HitEps;
    const bottom = box.bottom - HitEps;
    if (left >= right || top >= bottom) continue;
    let start = 0;
    let end = 1;
    const clip = (direction: number, distance: number) => {
      if (direction === 0) return distance >= 0;
      const ratio = distance / direction;
      if (direction < 0) {
        if (ratio > end) return false;
        if (ratio > start) start = ratio;
      } else {
        if (ratio < start) return false;
        if (ratio < end) end = ratio;
      }
      return true;
    };
    if (
      clip(-dx, a.x - left) &&
      clip(dx, right - a.x) &&
      clip(-dy, a.y - top) &&
      clip(dy, bottom - a.y) &&
      start <= end
    ) {
      return true;
    }
  }
  return false;
}

function bezierHits(
  source: Point,
  sourcePosition: Side,
  target: Point,
  targetPosition: Side,
  obstacles: readonly Box[],
): boolean {
  const c1 = controlPoint(
    sourcePosition,
    source.x,
    source.y,
    target.x,
    target.y,
  );
  const c2 = controlPoint(
    targetPosition,
    target.x,
    target.y,
    source.x,
    source.y,
  );
  const stack: Array<[Point, Point, Point, Point]> = [[source, c1, c2, target]];
  while (stack.length > 0) {
    const [p0, p1, p2, p3] = stack.pop() as [Point, Point, Point, Point];
    if (curveOffChord(p0, p1, p2, p3) > 2 && stack.length < 80) {
      const parts = splitCubic(p0, p1, p2, p3);
      stack.push([parts[3], parts[4], parts[5], parts[6]]);
      stack.push([parts[0], parts[1], parts[2], parts[3]]);
      continue;
    }
    if (segmentHits(p0, p3, obstacles)) return true;
  }
  return false;
}

function roundKey(value: number): number {
  return Math.round(value * 10) / 10;
}

function routePoints(
  source: Point,
  target: Point,
  obstacles: readonly Box[],
): Point[] | null {
  let minX = Math.min(source.x, target.x);
  let maxX = Math.max(source.x, target.x);
  let minY = Math.min(source.y, target.y);
  let maxY = Math.max(source.y, target.y);
  for (const box of obstacles) {
    minX = Math.min(minX, box.left);
    maxX = Math.max(maxX, box.right);
    minY = Math.min(minY, box.top);
    maxY = Math.max(maxY, box.bottom);
  }
  const xs = [source.x, target.x, minX - OutsidePad, maxX + OutsidePad];
  const ys = [source.y, target.y, minY - OutsidePad, maxY + OutsidePad];
  for (const box of obstacles) {
    xs.push(box.left, box.right);
    ys.push(box.top, box.bottom);
  }
  const unique = (values: number[]) =>
    [...new Set(values.map(roundKey))].sort((a, b) => a - b);
  const gridX = unique(xs);
  const gridY = unique(ys);
  const points: Point[] = [];
  const pointId = new Map<string, number>();
  const add = (x: number, y: number) => {
    const key = `${roundKey(x)},${roundKey(y)}`;
    const existing = pointId.get(key);
    if (existing !== undefined) return existing;
    const id = points.length;
    points.push({ x, y });
    pointId.set(key, id);
    return id;
  };
  const startId = add(source.x, source.y);
  const goalId = add(target.x, target.y);
  for (const x of gridX) {
    for (const y of gridY) add(x, y);
  }

  const columns = new Map<number, number[]>();
  const rows = new Map<number, number[]>();
  points.forEach((point, id) => {
    const column = columns.get(roundKey(point.x)) ?? [];
    column.push(id);
    columns.set(roundKey(point.x), column);
    const row = rows.get(roundKey(point.y)) ?? [];
    row.push(id);
    rows.set(roundKey(point.y), row);
  });
  for (const column of columns.values()) {
    column.sort((a, b) => points[a].y - points[b].y);
  }
  for (const row of rows.values()) {
    row.sort((a, b) => points[a].x - points[b].x);
  }

  const neighbors = new Map<number, number[]>();
  const link = (ids: number[]) => {
    for (let index = 0; index < ids.length - 1; index += 1) {
      const from = ids[index];
      const to = ids[index + 1];
      if (from === to) continue;
      if (segmentHits(points[from], points[to], obstacles)) continue;
      const forward = neighbors.get(from) ?? [];
      forward.push(to);
      neighbors.set(from, forward);
      const backward = neighbors.get(to) ?? [];
      backward.push(from);
      neighbors.set(to, backward);
    }
  };
  for (const column of columns.values()) link(column);
  for (const row of rows.values()) link(row);

  type Step = { id: number; g: number; f: number; dir: number; key: string };
  const heap: Step[] = [];
  const swap = (left: number, right: number) => {
    const saved = heap[left];
    heap[left] = heap[right];
    heap[right] = saved;
  };
  const bubbleUp = (index: number) => {
    while (index > 0) {
      const parent = Math.floor((index - 1) / 2);
      if (heap[parent].f <= heap[index].f) break;
      swap(parent, index);
      index = parent;
    }
  };
  const bubbleDown = (index: number) => {
    for (;;) {
      const left = index * 2 + 1;
      const right = left + 1;
      let smallest = index;
      if (left < heap.length && heap[left].f < heap[smallest].f)
        smallest = left;
      if (right < heap.length && heap[right].f < heap[smallest].f) {
        smallest = right;
      }
      if (smallest === index) break;
      swap(index, smallest);
      index = smallest;
    }
  };
  const best = new Map<string, number>();
  const cameFrom = new Map<string, string>();
  const heuristic = (id: number) =>
    Math.abs(points[id].x - target.x) + Math.abs(points[id].y - target.y);
  const push = (step: Step) => {
    const known = best.get(step.key);
    if (known !== undefined && known <= step.g) return;
    best.set(step.key, step.g);
    heap.push(step);
    bubbleUp(heap.length - 1);
  };
  push({
    id: startId,
    g: 0,
    f: heuristic(startId),
    dir: 0,
    key: `${startId}:0`,
  });
  let goalKey: string | null = null;
  let guard = points.length * 8;
  while (heap.length > 0 && guard > 0) {
    guard -= 1;
    const current = heap[0];
    swap(0, heap.length - 1);
    heap.pop();
    bubbleDown(0);
    if ((best.get(current.key) ?? Infinity) < current.g) continue;
    if (current.id === goalId) {
      goalKey = current.key;
      break;
    }
    const from = points[current.id];
    for (const nextId of neighbors.get(current.id) ?? []) {
      const next = points[nextId];
      const dir =
        Math.abs(next.x - from.x) >= Math.abs(next.y - from.y)
          ? next.x >= from.x
            ? 1
            : 2
          : next.y >= from.y
            ? 3
            : 4;
      const bend = current.dir !== 0 && current.dir !== dir ? 24 : 0;
      const g =
        current.g +
        Math.abs(next.x - from.x) +
        Math.abs(next.y - from.y) +
        bend;
      const key = `${nextId}:${dir}`;
      if ((best.get(key) ?? Infinity) <= g) continue;
      cameFrom.set(key, current.key);
      push({ id: nextId, g, f: g + heuristic(nextId), dir, key });
    }
  }
  if (!goalKey) return null;

  const reversed: Point[] = [];
  let cursor: string | undefined = goalKey;
  const seen = new Set<string>();
  while (cursor && !seen.has(cursor)) {
    seen.add(cursor);
    const id = Number(cursor.split(':')[0]);
    reversed.push(points[id]);
    if (id === startId) break;
    cursor = cameFrom.get(cursor);
  }
  reversed.reverse();
  const compact: Point[] = [];
  for (const point of reversed) {
    const prev = compact[compact.length - 2];
    const last = compact[compact.length - 1];
    if (
      prev &&
      last &&
      ((Math.abs(prev.x - last.x) < 0.01 &&
        Math.abs(last.x - point.x) < 0.01) ||
        (Math.abs(prev.y - last.y) < 0.01 && Math.abs(last.y - point.y) < 0.01))
    ) {
      compact[compact.length - 1] = point;
      continue;
    }
    compact.push(point);
  }
  if (compact.length < 2) return null;
  compact[0] = source;
  compact[compact.length - 1] = target;
  return compact;
}

function routeClear(
  source: Point,
  target: Point,
  sourcePosition: Side,
  targetPosition: Side,
  nodes: readonly ClearanceNode[],
  sourceId: string,
  targetId: string,
): Point[] | null {
  const obstacles = [
    ...cardBoxes(nodes, sourceId, targetId),
    ...endpointBoxes(nodes, sourceId, targetId),
  ];
  const start = outward(source, sourcePosition, Clearance);
  const goal = outward(target, targetPosition, Clearance);
  const routed =
    routePoints(start, goal, obstacles) ??
    routePoints(source, target, obstacles);
  if (!routed) return null;
  const points = [source, ...routed, target];
  const compact: Point[] = [];
  for (const point of points) {
    const prev = compact[compact.length - 2];
    const last = compact[compact.length - 1];
    if (
      last &&
      Math.abs(last.x - point.x) < 0.01 &&
      Math.abs(last.y - point.y) < 0.01
    ) {
      continue;
    }
    if (
      prev &&
      last &&
      ((Math.abs(prev.x - last.x) < 0.01 &&
        Math.abs(last.x - point.x) < 0.01) ||
        (Math.abs(prev.y - last.y) < 0.01 && Math.abs(last.y - point.y) < 0.01))
    ) {
      compact[compact.length - 1] = point;
      continue;
    }
    compact.push(point);
  }
  if (compact.length < 2) return null;
  compact[0] = source;
  compact[compact.length - 1] = target;
  return compact;
}

function roundedPath(points: Point[]): string {
  if (points.length < 2) return '';
  if (points.length === 2) {
    return `M ${points[0].x} ${points[0].y} L ${points[1].x} ${points[1].y}`;
  }
  let path = `M ${points[0].x} ${points[0].y}`;
  for (let index = 1; index < points.length - 1; index += 1) {
    const prev = points[index - 1];
    const current = points[index];
    const next = points[index + 1];
    const inLength = Math.hypot(current.x - prev.x, current.y - prev.y);
    const outLength = Math.hypot(next.x - current.x, next.y - current.y);
    const radius = Math.min(CornerRadius, inLength / 2, outLength / 2);
    if (radius < 1 || inLength === 0 || outLength === 0) {
      path += ` L ${current.x} ${current.y}`;
      continue;
    }
    const before = {
      x: current.x - ((current.x - prev.x) / inLength) * radius,
      y: current.y - ((current.y - prev.y) / inLength) * radius,
    };
    const after = {
      x: current.x + ((next.x - current.x) / outLength) * radius,
      y: current.y + ((next.y - current.y) / outLength) * radius,
    };
    path += ` L ${before.x} ${before.y} Q ${current.x} ${current.y} ${after.x} ${after.y}`;
  }
  const last = points[points.length - 1];
  path += ` L ${last.x} ${last.y}`;
  return path;
}

function labelPoint(points: Point[]): Point {
  let length = 0;
  const spans: number[] = [];
  for (let index = 1; index < points.length; index += 1) {
    const span = Math.hypot(
      points[index].x - points[index - 1].x,
      points[index].y - points[index - 1].y,
    );
    spans.push(span);
    length += span;
  }
  let remain = length / 2;
  for (let index = 0; index < spans.length; index += 1) {
    if (remain <= spans[index]) {
      const from = points[index];
      const to = points[index + 1];
      const ratio = spans[index] === 0 ? 0 : remain / spans[index];
      return {
        x: from.x + (to.x - from.x) * ratio,
        y: from.y + (to.y - from.y) * ratio,
      };
    }
    remain -= spans[index];
  }
  return points[points.length - 1] ?? points[0];
}

function bezierSamples(
  source: Point,
  sourcePosition: Side,
  target: Point,
  targetPosition: Side,
): Point[] {
  const c1 = controlPoint(
    sourcePosition,
    source.x,
    source.y,
    target.x,
    target.y,
  );
  const c2 = controlPoint(
    targetPosition,
    target.x,
    target.y,
    source.x,
    source.y,
  );
  const points: Point[] = [];
  for (let step = 0; step <= 16; step += 1) {
    const t = step / 16;
    const u = 1 - t;
    points.push({
      x:
        u * u * u * source.x +
        3 * u * u * t * c1.x +
        3 * u * t * t * c2.x +
        t * t * t * target.x,
      y:
        u * u * u * source.y +
        3 * u * u * t * c1.y +
        3 * u * t * t * c2.y +
        t * t * t * target.y,
    });
  }
  return points;
}

function routesOverlap(
  left: readonly Point[],
  right: readonly Point[],
): boolean {
  for (let a = 1; a < left.length; a += 1) {
    for (let b = 1; b < right.length; b += 1) {
      const a1 = left[a - 1];
      const a2 = left[a];
      const b1 = right[b - 1];
      const b2 = right[b];
      const horizontal =
        Math.abs(a1.y - a2.y) < 0.6 && Math.abs(b1.y - b2.y) < 0.6;
      const vertical =
        Math.abs(a1.x - a2.x) < 0.6 && Math.abs(b1.x - b2.x) < 0.6;
      if (horizontal && Math.abs(a1.y - b1.y) < 1.5) {
        const shared =
          Math.min(Math.max(a1.x, a2.x), Math.max(b1.x, b2.x)) -
          Math.max(Math.min(a1.x, a2.x), Math.min(b1.x, b2.x));
        if (shared > 6) return true;
      }
      if (vertical && Math.abs(a1.x - b1.x) < 1.5) {
        const shared =
          Math.min(Math.max(a1.y, a2.y), Math.max(b1.y, b2.y)) -
          Math.max(Math.min(a1.y, a2.y), Math.min(b1.y, b2.y));
        if (shared > 6) return true;
      }
    }
  }
  return false;
}

function shiftAttempts(points: Point[], lane: number): Point[][] {
  const gap = lane * LaneGap;
  return [
    points.map((point, index) =>
      index === 0 || index === points.length - 1
        ? point
        : { x: point.x, y: point.y - gap },
    ),
    points.map((point, index) =>
      index === 0 || index === points.length - 1
        ? point
        : { x: point.x, y: point.y + gap },
    ),
    points.map((point, index) =>
      index === 0 || index === points.length - 1
        ? point
        : { x: point.x - gap, y: point.y },
    ),
    points.map((point, index) =>
      index === 0 || index === points.length - 1
        ? point
        : { x: point.x + gap, y: point.y },
    ),
  ];
}

function estimatedRoute(
  edge: ClearanceEdge,
  nodes: readonly ClearanceNode[],
): Point[] | null {
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const source = byId.get(edge.source);
  const target = byId.get(edge.target);
  if (!source || !target) return null;
  const sourceSize = nodeSize(source);
  const targetSize = nodeSize(target);
  const sourceOrigin = absoluteTopLeft(source, byId);
  const targetOrigin = absoluteTopLeft(target, byId);
  const tool =
    edge.sourceHandle === 'tool' || edge.sourceHandle === 'agentBottom';
  const sourcePoint =
    edge.sourceX !== undefined && edge.sourceY !== undefined
      ? { x: edge.sourceX, y: edge.sourceY }
      : tool
        ? {
            x: sourceOrigin.left + sourceSize.width / 2,
            y: sourceOrigin.top + sourceSize.height,
          }
        : {
            x: sourceOrigin.left + sourceSize.width,
            y: sourceOrigin.top + sourceSize.height / 2,
          };
  const targetPoint =
    edge.targetX !== undefined && edge.targetY !== undefined
      ? { x: edge.targetX, y: edge.targetY }
      : tool
        ? {
            x: targetOrigin.left + targetSize.width / 2,
            y: targetOrigin.top,
          }
        : {
            x: targetOrigin.left,
            y: targetOrigin.top + targetSize.height / 2,
          };
  const sourcePosition =
    edge.sourcePosition ?? (tool ? Position.Bottom : Position.Right);
  const targetPosition =
    edge.targetPosition ?? (tool ? Position.Top : Position.Left);
  const obstacles = cardBoxes(nodes, edge.source, edge.target);
  if (
    !bezierHits(
      sourcePoint,
      sourcePosition,
      targetPoint,
      targetPosition,
      obstacles,
    )
  ) {
    return bezierSamples(
      sourcePoint,
      sourcePosition,
      targetPoint,
      targetPosition,
    );
  }
  return (
    routeClear(
      sourcePoint,
      targetPoint,
      sourcePosition,
      targetPosition,
      nodes,
      edge.source,
      edge.target,
    ) ?? bezierSamples(sourcePoint, sourcePosition, targetPoint, targetPosition)
  );
}

function shiftUntilClear(
  points: Point[],
  others: readonly (readonly Point[])[],
  obstacles: readonly Box[],
): Point[] {
  if (points.length < 2) return points;
  if (!others.some((route) => routesOverlap(points, route))) return points;
  for (let lane = 1; lane <= 6; lane += 1) {
    for (const attempt of shiftAttempts(points, lane)) {
      if (pathPointsHitBoxes(attempt, obstacles)) continue;
      if (others.some((route) => routesOverlap(attempt, route))) continue;
      return attempt;
    }
  }
  return points;
}

function separatedPoints(
  points: Point[],
  args: PathArgs,
  obstacles: readonly Box[],
): Point[] {
  if (!args.edgeId || !args.edges || args.edges.length < 2) return points;
  const ordered = [...args.edges].sort((a, b) => a.id.localeCompare(b.id));
  const bases = new Map<string, Point[]>();
  const routeObstacles = new Map<string, Box[]>();
  for (const edge of ordered) {
    const other = estimatedRoute(edge, args.nodes);
    if (!other) continue;
    bases.set(edge.id, other);
    routeObstacles.set(edge.id, [
      ...cardBoxes(args.nodes, edge.source, edge.target),
      ...endpointBoxes(args.nodes, edge.source, edge.target),
    ]);
  }
  if (!bases.has(args.edgeId)) bases.set(args.edgeId, points);
  routeObstacles.set(args.edgeId, [
    ...obstacles,
    ...endpointBoxes(args.nodes, args.sourceId, args.targetId),
  ]);
  const placed = new Map<string, Point[]>();
  for (const edge of ordered) {
    const base = bases.get(edge.id);
    if (!base) continue;
    const others: Point[][] = [];
    for (const other of ordered) {
      if (other.id === edge.id) continue;
      const route = placed.get(other.id) ?? bases.get(other.id);
      if (route) others.push(route);
    }
    placed.set(
      edge.id,
      shiftUntilClear(
        edge.id === args.edgeId ? points : base,
        others,
        routeObstacles.get(edge.id) ?? obstacles,
      ),
    );
  }
  return placed.get(args.edgeId) ?? points;
}

export function resolveEdgePath({
  sourceX,
  sourceY,
  targetX,
  targetY,
  sourcePosition,
  targetPosition,
  sourceId,
  targetId,
  nodes,
  edgeId,
  edges,
}: PathArgs): { path: string; labelX: number; labelY: number } {
  const source = { x: sourceX, y: sourceY };
  const target = { x: targetX, y: targetY };
  const obstacles = cardBoxes(nodes, sourceId, targetId);
  const [bezier, bezierX, bezierY] = getBezierPath({
    sourceX,
    sourceY,
    sourcePosition,
    targetX,
    targetY,
    targetPosition,
  });
  const clear = !bezierHits(
    source,
    sourcePosition,
    target,
    targetPosition,
    obstacles,
  );
  const base = clear
    ? bezierSamples(source, sourcePosition, target, targetPosition)
    : (routeClear(
        source,
        target,
        sourcePosition,
        targetPosition,
        nodes,
        sourceId,
        targetId,
      ) ?? bezierSamples(source, sourcePosition, target, targetPosition));
  const points = separatedPoints(
    base,
    {
      sourceX,
      sourceY,
      targetX,
      targetY,
      sourcePosition,
      targetPosition,
      sourceId,
      targetId,
      nodes,
      edgeId,
      edges,
    },
    obstacles,
  );
  if (clear && points === base) {
    return { path: bezier, labelX: bezierX, labelY: bezierY };
  }
  const label = labelPoint(points);
  return { path: roundedPath(points), labelX: label.x, labelY: label.y };
}

export function pointsAroundCards(args: PathArgs): Point[] | null {
  const source = { x: args.sourceX, y: args.sourceY };
  const target = { x: args.targetX, y: args.targetY };
  const obstacles = cardBoxes(args.nodes, args.sourceId, args.targetId);
  if (
    !bezierHits(
      source,
      args.sourcePosition,
      target,
      args.targetPosition,
      obstacles,
    )
  ) {
    return null;
  }
  const routed = routeClear(
    source,
    target,
    args.sourcePosition,
    args.targetPosition,
    args.nodes,
    args.sourceId,
    args.targetId,
  );
  if (!routed) return null;
  return separatedPoints(routed, args, obstacles);
}

export function pathPointsHitBoxes(
  points: readonly Point[],
  boxes: readonly Box[],
): boolean {
  for (let index = 1; index < points.length; index += 1) {
    if (segmentHits(points[index - 1], points[index], boxes)) return true;
  }
  return false;
}
