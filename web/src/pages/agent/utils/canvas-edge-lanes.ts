import { Position, useStore } from '@xyflow/react';
import useGraphStore from '../store';

/**
 * Curves that leave nearby handles can run through the same narrow gap and
 * sit on top of each other. Each later edge moves sideways until the gap
 * between the lines is wide enough to see both.
 */

export type LanePoint = { x: number; y: number };
export type LaneBox = {
  left: number;
  top: number;
  right: number;
  bottom: number;
};

export type ClearanceEdge = {
  id: string;
  source: string;
  target: string;
  sourceX: number;
  sourceY: number;
  targetX: number;
  targetY: number;
  sourcePosition: Position;
  targetPosition: Position;
};

const CloseEnough = 14;
const MinCloseSamples = 4;
const ShiftSteps = [16, -16, 32, -32, 48, -48, 64, -64];

type LookupHandle = {
  id?: string | null;
  x: number;
  y: number;
  width: number;
  height: number;
  position: Position;
};

type LookupNode = {
  internals: {
    positionAbsolute: { x: number; y: number };
    handleBounds?: {
      source: LookupHandle[] | null;
      target: LookupHandle[] | null;
    };
  };
};

function segmentHitsBox(a: LanePoint, b: LanePoint, box: LaneBox): boolean {
  let start = 0;
  let end = 1;
  const dx = b.x - a.x;
  const dy = b.y - a.y;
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
  return (
    clip(-dx, a.x - box.left) &&
    clip(dx, box.right - a.x) &&
    clip(-dy, a.y - box.top) &&
    clip(dy, box.bottom - a.y) &&
    start <= end
  );
}

function pathHitsBoxes(
  points: readonly LanePoint[],
  boxes: readonly LaneBox[],
): boolean {
  for (let index = 1; index < points.length; index += 1) {
    for (const box of boxes) {
      if (segmentHitsBox(points[index - 1], points[index], box)) return true;
    }
  }
  return false;
}

function resample(points: readonly LanePoint[], count: number): LanePoint[] {
  if (points.length < 2) return points.map((point) => ({ ...point }));
  const spans: number[] = [];
  let length = 0;
  for (let index = 1; index < points.length; index += 1) {
    const span = Math.hypot(
      points[index].x - points[index - 1].x,
      points[index].y - points[index - 1].y,
    );
    spans.push(span);
    length += span;
  }
  const samples: LanePoint[] = [];
  for (let step = 0; step <= count; step += 1) {
    let remain = (length * step) / count;
    let index = 0;
    while (index < spans.length - 1 && remain > spans[index]) {
      remain -= spans[index];
      index += 1;
    }
    const from = points[index];
    const to = points[index + 1] ?? from;
    const ratio = spans[index] === 0 ? 0 : remain / spans[index];
    samples.push({
      x: from.x + (to.x - from.x) * ratio,
      y: from.y + (to.y - from.y) * ratio,
    });
  }
  return samples;
}

function tooClose(
  path: readonly LanePoint[],
  other: readonly LanePoint[],
): boolean {
  if (path.length < 2 || other.length < 2) return false;
  const sampled = resample(path, 64);
  const otherSampled = resample(other, 64);
  const start = 4;
  const end = sampled.length - 4;
  let close = 0;
  for (let index = start; index < end; index += 1) {
    const point = sampled[index];
    let best = Number.POSITIVE_INFINITY;
    for (const sample of otherSampled) {
      best = Math.min(best, Math.hypot(point.x - sample.x, point.y - sample.y));
    }
    if (best < CloseEnough) close += 1;
    if (best < 8) return true;
  }
  return close >= MinCloseSamples;
}

function overlapsAny(
  path: readonly LanePoint[],
  placed: readonly (readonly LanePoint[])[],
): boolean {
  return placed.some((other) => tooClose(path, other) || tooClose(other, path));
}

function shifted(
  points: readonly LanePoint[],
  dx: number,
  dy: number,
): LanePoint[] {
  const last = points.length - 1;
  const dense = points.length > 8;
  return points.map((point, index) => {
    if (index === 0 || index === last) return { x: point.x, y: point.y };
    const weight = dense ? Math.sin((Math.PI * index) / last) : 1;
    return { x: point.x + dx * weight, y: point.y + dy * weight };
  });
}

function mostlyVertical(points: readonly LanePoint[]): boolean {
  const first = points[0];
  const last = points[points.length - 1];
  return Math.abs(last.y - first.y) >= Math.abs(last.x - first.x);
}

export function pathsOverlap(
  path: readonly LanePoint[],
  placed: readonly (readonly LanePoint[])[],
): boolean {
  return overlapsAny(path, placed);
}

export function boxesAlongPaths(
  placed: readonly (readonly LanePoint[])[],
  source: LanePoint,
  target: LanePoint,
): LaneBox[] {
  const boxes: LaneBox[] = [];
  for (const path of placed) {
    const sampled = resample(path, 48);
    for (const point of sampled) {
      if (Math.hypot(point.x - source.x, point.y - source.y) < 36) continue;
      if (Math.hypot(point.x - target.x, point.y - target.y) < 36) continue;
      boxes.push({
        left: point.x - 12,
        top: point.y - 12,
        right: point.x + 12,
        bottom: point.y + 12,
      });
    }
  }
  return boxes;
}

export function separateEdgePoints(
  points: readonly LanePoint[],
  placed: readonly (readonly LanePoint[])[],
  obstacles: readonly LaneBox[],
): LanePoint[] {
  if (points.length < 2 || !overlapsAny(points, placed)) {
    return points.map((point) => ({ x: point.x, y: point.y }));
  }
  const vertical = mostlyVertical(points);
  for (const step of ShiftSteps) {
    const candidate = shifted(points, vertical ? step : 0, vertical ? 0 : step);
    if (pathHitsBoxes(candidate, obstacles)) continue;
    if (overlapsAny(candidate, placed)) continue;
    return candidate;
  }
  return points.map((point) => ({ x: point.x, y: point.y }));
}

function handlePoint(
  lookup: Map<string, LookupNode>,
  nodeId: string,
  handleId: string | null | undefined,
  kind: 'source' | 'target',
): { x: number; y: number; position: Position } | null {
  const node = lookup.get(nodeId);
  if (!node) return null;
  const bounds =
    kind === 'source'
      ? node.internals.handleBounds?.source
      : node.internals.handleBounds?.target;
  const handle =
    (handleId ? bounds?.find((item) => item.id === handleId) : undefined) ??
    bounds?.[0];
  if (!handle) return null;
  const origin = node.internals.positionAbsolute;
  const x = origin.x + handle.x;
  const y = origin.y + handle.y;
  switch (handle.position) {
    case Position.Left:
      return { x, y: y + handle.height / 2, position: handle.position };
    case Position.Right:
      return {
        x: x + handle.width,
        y: y + handle.height / 2,
        position: handle.position,
      };
    case Position.Top:
      return { x: x + handle.width / 2, y, position: handle.position };
    case Position.Bottom:
    default:
      return {
        x: x + handle.width / 2,
        y: y + handle.height,
        position: handle.position,
      };
  }
}

function collectClearanceEdges(
  edges: ReadonlyArray<{
    id: string;
    source: string;
    target: string;
    sourceHandle?: string | null;
    targetHandle?: string | null;
  }>,
  lookup: Map<string, LookupNode>,
): ClearanceEdge[] {
  const collected: ClearanceEdge[] = [];
  for (const edge of edges) {
    const source = handlePoint(
      lookup,
      edge.source,
      edge.sourceHandle,
      'source',
    );
    const target = handlePoint(
      lookup,
      edge.target,
      edge.targetHandle,
      'target',
    );
    if (!source || !target) continue;
    collected.push({
      id: edge.id,
      source: edge.source,
      target: edge.target,
      sourceX: source.x,
      sourceY: source.y,
      targetX: target.x,
      targetY: target.y,
      sourcePosition: source.position,
      targetPosition: target.position,
    });
  }
  return collected;
}

function sameClearanceEdges(
  left: ClearanceEdge[],
  right: ClearanceEdge[],
): boolean {
  if (left === right) return true;
  if (left.length !== right.length) return false;
  for (let index = 0; index < left.length; index += 1) {
    const a = left[index];
    const b = right[index];
    if (
      a.id !== b.id ||
      a.source !== b.source ||
      a.target !== b.target ||
      a.sourceX !== b.sourceX ||
      a.sourceY !== b.sourceY ||
      a.targetX !== b.targetX ||
      a.targetY !== b.targetY ||
      a.sourcePosition !== b.sourcePosition ||
      a.targetPosition !== b.targetPosition
    ) {
      return false;
    }
  }
  return true;
}

export function useClearanceEdges(): ClearanceEdge[] {
  const edges = useGraphStore((state) => state.edges);
  return useStore(
    (state) =>
      collectClearanceEdges(
        edges,
        state.nodeLookup as unknown as Map<string, LookupNode>,
      ),
    sameClearanceEdges,
  );
}
