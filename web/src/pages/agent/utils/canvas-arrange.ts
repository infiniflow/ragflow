import dagre from '@dagrejs/dagre';
import { NodeHandleId, Operator } from '../constant';

/**
 * One left-to-right arrange. Dagre places the main flow. Switch and
 * Categorize outputs are stacked by handle order, deepest fan-out first,
 * and claimed nodes are not reordered by a shallower branch. A handle does
 * not absorb another handle's direct targets, including members of a nested
 * switch. Tool and agentBottom columns reserve their height so the next card
 * stays below them, and those final positions count when a frame grows or
 * rejects a child move. Selected cards shift down off stationary cards and
 * off each other, taking their attachment column with them. A frame that
 * grows after tools are placed pushes the siblings it would cover.
 * Notes follow cards they fully cover. Edge records are not rewritten.
 * A curve that would cross a card is drawn around it.
 */

const RankGap = 80;
const NodeGap = 40;
const FramePad = 24;
const DefaultWidth = 200;
const DefaultHeight = 100;

const FanoutLabels = new Set<string>([
  Operator.Switch,
  Operator.Categorize,
  Operator.ScoredSwitch,
]);

const FrameLabels = new Set<string>([Operator.Iteration, Operator.Loop]);

const AttachmentHandles = new Set<string>([
  NodeHandleId.Tool,
  NodeHandleId.AgentBottom,
]);

export type ArrangeNode = {
  id: string;
  position: { x: number; y: number };
  width?: number | null;
  height?: number | null;
  measured?: { width?: number | null; height?: number | null } | null;
  parentId?: string;
  selected?: boolean;
  data?: { label?: string };
  type?: string;
  style?: { width?: number | string; height?: number | string };
};

export type ArrangeEdge = {
  source: string;
  target: string;
  sourceHandle?: string | null;
};

export type ArrangeCanvasOptions = {
  handleY?: (nodeId: string, handleId: string) => number | undefined;
};

type Pos = { x: number; y: number };
type Size = { width: number; height: number };
type Box = { left: number; top: number; right: number; bottom: number };

type FlowEdge = {
  source: string;
  target: string;
  sourceHandle: string;
};

type Block = {
  width: number;
  height: number;
  positions: Map<string, Pos>;
};

type Ctx = {
  list: ArrangeNode[];
  byId: Map<string, ArrangeNode>;
  parentOf: Map<string, string | undefined>;
  children: Map<string, ArrangeNode[]>;
  pos: Map<string, Pos>;
  original: Map<string, Pos>;
  size: Map<string, Size>;
  originalSize: Map<string, Size>;
  reposition: Set<string>;
  full: boolean;
  attachmentTargets: Set<string>;
  flowEdges: FlowEdge[];
  attachmentEdges: FlowEdge[];
  handleY?: ArrangeCanvasOptions['handleY'];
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

function nodeSize(node: ArrangeNode): Size {
  return {
    width:
      positive(node.measured?.width) ??
      positive(node.width) ??
      styleNumber(node.style?.width) ??
      DefaultWidth,
    height:
      positive(node.measured?.height) ??
      positive(node.height) ??
      styleNumber(node.style?.height) ??
      DefaultHeight,
  };
}

function labelOf(node: ArrangeNode | undefined): string {
  return node?.data?.label ?? '';
}

function isNote(node: ArrangeNode): boolean {
  return labelOf(node) === Operator.Note || node.type === 'noteNode';
}

function isPlaceholder(node: ArrangeNode): boolean {
  return (
    labelOf(node) === Operator.Placeholder || node.type === 'placeholderNode'
  );
}

function isAttachmentEdge(edge: ArrangeEdge): boolean {
  return AttachmentHandles.has(edge.sourceHandle ?? '');
}

function containerOf(node: ArrangeNode): string | undefined {
  return node.parentId || undefined;
}

function boxOf(centerX: number, top: number, size: Size): Box {
  return {
    left: centerX - size.width / 2,
    top,
    right: centerX + size.width / 2,
    bottom: top + size.height,
  };
}

function overlaps(a: Box, b: Box): boolean {
  return (
    a.left < b.right - 0.5 &&
    a.right > b.left + 0.5 &&
    a.top < b.bottom - 0.5 &&
    a.bottom > b.top + 0.5
  );
}

function containsBox(outer: Box, inner: Box): boolean {
  return (
    inner.left >= outer.left - 0.5 &&
    inner.top >= outer.top - 0.5 &&
    inner.right <= outer.right + 0.5 &&
    inner.bottom <= outer.bottom + 0.5
  );
}

function absTopLeft(
  ctx: Ctx,
  id: string,
  positions: Map<string, Pos>,
  sizes: Map<string, Size>,
): {
  left: number;
  top: number;
} {
  const parent = ctx.parentOf.get(id);
  const pos = positions.get(id) ?? { x: 0, y: 0 };
  const size = sizes.get(id) ?? {
    width: DefaultWidth,
    height: DefaultHeight,
  };
  const localLeft = pos.x - size.width / 2;
  const localTop = pos.y;
  if (!parent) return { left: localLeft, top: localTop };
  const base = absTopLeft(ctx, parent, positions, sizes);
  return { left: base.left + localLeft, top: base.top + localTop };
}

function absPoint(
  ctx: Ctx,
  id: string,
  positions: Map<string, Pos>,
  sizes: Map<string, Size>,
): Pos {
  const origin = absTopLeft(ctx, id, positions, sizes);
  const size = sizes.get(id) ?? {
    width: DefaultWidth,
    height: DefaultHeight,
  };
  return { x: origin.left + size.width / 2, y: origin.top };
}

function setAbs(ctx: Ctx, id: string, centerX: number, top: number) {
  const parent = ctx.parentOf.get(id);
  if (!parent) {
    ctx.pos.set(id, { x: centerX, y: top });
    return;
  }
  const origin = absTopLeft(ctx, parent, ctx.pos, ctx.size);
  ctx.pos.set(id, { x: centerX - origin.left, y: top - origin.top });
}

function directChildren(
  ctx: Ctx,
  containerId: string | undefined,
): ArrangeNode[] {
  if (containerId) return ctx.children.get(containerId) ?? [];
  return ctx.list.filter((node) => !containerOf(node));
}

function isFrame(ctx: Ctx, id: string): boolean {
  const node = ctx.byId.get(id);
  if (!node) return false;
  if (FrameLabels.has(labelOf(node))) return true;
  return (ctx.children.get(id)?.length ?? 0) > 0;
}

function canResize(ctx: Ctx, id: string): boolean {
  if (ctx.full) return true;
  return ctx.byId.get(id)?.selected === true;
}

function subtreeIds(ctx: Ctx, rootId: string): string[] {
  const ids = [rootId];
  const stack = [rootId];
  while (stack.length > 0) {
    const id = stack.pop() as string;
    for (const child of ctx.children.get(id) ?? []) {
      ids.push(child.id);
      stack.push(child.id);
    }
  }
  return ids;
}

function hasRepositionedDescendant(ctx: Ctx, id: string): boolean {
  const stack = [id];
  while (stack.length > 0) {
    const current = stack.pop() as string;
    for (const child of ctx.children.get(current) ?? []) {
      if (ctx.reposition.has(child.id)) return true;
      stack.push(child.id);
    }
  }
  return false;
}

function buildScope(ctx: Ctx) {
  const selected = ctx.list.filter((node) => node.selected);
  ctx.full = selected.length <= 1;
  if (ctx.full) {
    for (const node of ctx.list) {
      if (!isNote(node) && !isPlaceholder(node)) ctx.reposition.add(node.id);
    }
    return;
  }

  const add = (id: string) => {
    if (!ctx.reposition.has(id)) ctx.reposition.add(id);
  };

  for (const node of selected) {
    if (!isNote(node) && !isPlaceholder(node)) add(node.id);
  }

  const growAttachments = () => {
    let grew = true;
    while (grew) {
      grew = false;
      for (const edge of ctx.attachmentEdges) {
        if (
          ctx.reposition.has(edge.source) &&
          !ctx.reposition.has(edge.target)
        ) {
          add(edge.target);
          grew = true;
        }
      }
    }
  };
  growAttachments();

  const selectedFrames = selected.filter((node) => isFrame(ctx, node.id));
  const stack = selectedFrames.map((node) => node.id);
  while (stack.length > 0) {
    const id = stack.pop() as string;
    for (const child of ctx.children.get(id) ?? []) {
      if (isNote(child) || isPlaceholder(child)) continue;
      if (!ctx.reposition.has(child.id)) {
        add(child.id);
        stack.push(child.id);
      }
    }
  }
  growAttachments();
}

function compareHandles(
  ctx: Ctx,
  nodeId: string,
  a: { id: string; y: number },
  b: { id: string; y: number },
): number {
  const ya = ctx.handleY?.(nodeId, a.id);
  const yb = ctx.handleY?.(nodeId, b.id);
  const aOk = typeof ya === 'number' && Number.isFinite(ya);
  const bOk = typeof yb === 'number' && Number.isFinite(yb);
  if (aOk && bOk && ya !== yb) return (ya as number) - (yb as number);
  if (aOk !== bOk) return aOk ? -1 : 1;
  const idCmp = a.id.localeCompare(b.id, undefined, { numeric: true });
  if (idCmp !== 0) return idCmp;
  return a.y - b.y;
}

function layoutWithDagre(
  ids: string[],
  edges: Array<{ source: string; target: string }>,
  cardSize: (id: string) => Size,
  blocks: Map<string, Block>,
): Block {
  const uniqueIds = [...new Set(ids)];
  const positions = new Map<string, Pos>();
  if (uniqueIds.length === 0) {
    return { width: 0, height: 0, positions };
  }

  const graph = new dagre.graphlib.Graph();
  graph.setGraph({
    rankdir: 'LR',
    nodesep: NodeGap,
    ranksep: RankGap,
    marginx: 0,
    marginy: 0,
  });
  graph.setDefaultEdgeLabel(() => ({}));

  for (const id of uniqueIds) {
    const block = blocks.get(id);
    const size = block ?? cardSize(id);
    graph.setNode(id, {
      width: Math.max(1, size.width),
      height: Math.max(1, size.height),
    });
  }

  const idSet = new Set(uniqueIds);
  const seenEdges = new Set<string>();
  for (const edge of edges) {
    if (!idSet.has(edge.source) || !idSet.has(edge.target)) continue;
    if (edge.source === edge.target) continue;
    const key = `${edge.source}->${edge.target}`;
    if (seenEdges.has(key)) continue;
    seenEdges.add(key);
    graph.setEdge(edge.source, edge.target);
  }

  // Jest's jsdom build does not provide structuredClone, which dagre uses
  // while ordering ranks. The values it clones are plain node-id lists.
  if (typeof globalThis.structuredClone !== 'function') {
    globalThis.structuredClone = ((value: unknown) =>
      JSON.parse(JSON.stringify(value))) as typeof globalThis.structuredClone;
  }
  dagre.layout(graph);

  let minLeft = Infinity;
  let minTop = Infinity;
  for (const id of uniqueIds) {
    const node = graph.node(id);
    minLeft = Math.min(minLeft, node.x - node.width / 2);
    minTop = Math.min(minTop, node.y - node.height / 2);
  }

  let maxRight = 0;
  let maxBottom = 0;
  for (const id of uniqueIds) {
    const node = graph.node(id);
    const blockLeft = node.x - node.width / 2 - minLeft;
    const blockTop = node.y - node.height / 2 - minTop;
    const block = blocks.get(id);
    if (block) {
      for (const [childId, childPos] of block.positions) {
        const childSize = cardSize(childId);
        const x = blockLeft + childPos.x;
        const y = blockTop + childPos.y;
        positions.set(childId, { x, y });
        maxRight = Math.max(maxRight, x + childSize.width / 2);
        maxBottom = Math.max(maxBottom, y + childSize.height);
      }
    } else {
      const size = cardSize(id);
      const x = blockLeft + size.width / 2;
      const y = blockTop;
      positions.set(id, { x, y });
      maxRight = Math.max(maxRight, x + size.width / 2);
      maxBottom = Math.max(maxBottom, y + size.height);
    }
  }

  return {
    width: maxRight,
    height: maxBottom,
    positions,
  };
}

function sizeOf(ctx: Ctx, id: string): Size {
  return ctx.size.get(id) ?? { width: DefaultWidth, height: DefaultHeight };
}

function columnDepth(ctx: Ctx, id: string, seen = new Set<string>()): number {
  if (seen.has(id)) return 0;
  seen.add(id);
  let depth = 0;
  for (const edge of ctx.attachmentEdges) {
    if (edge.source !== id || !ctx.reposition.has(edge.target)) continue;
    depth +=
      NodeGap +
      sizeOf(ctx, edge.target).height +
      columnDepth(ctx, edge.target, seen);
  }
  return depth;
}

function rangesOverlap(
  left: number,
  right: number,
  otherLeft: number,
  otherRight: number,
): boolean {
  return left < otherRight - 0.5 && right > otherLeft + 0.5;
}

function separateAttachmentColumns(ctx: Ctx, positions: Map<string, Pos>) {
  const ids = [...positions.keys()];
  const limit = ids.length * ids.length + 1;
  for (let pass = 0; pass < limit; pass += 1) {
    let shift: { y: number; dy: number } | null = null;
    for (const id of ids) {
      const pos = positions.get(id);
      if (!pos) continue;
      const size = sizeOf(ctx, id);
      const depth = columnDepth(ctx, id);
      if (depth <= 0) continue;
      const left = pos.x - size.width / 2;
      const right = left + size.width;
      const floor = pos.y + size.height + depth;
      for (const otherId of ids) {
        if (otherId === id) continue;
        const other = positions.get(otherId);
        if (!other) continue;
        if (other.y < pos.y + size.height - 0.5) continue;
        if (other.y >= floor + NodeGap - 0.5) continue;
        const otherSize = sizeOf(ctx, otherId);
        const otherLeft = other.x - otherSize.width / 2;
        if (
          !rangesOverlap(left, right, otherLeft, otherLeft + otherSize.width)
        ) {
          continue;
        }
        const dy = floor + NodeGap - other.y;
        if (dy <= 0.5) continue;
        if (
          !shift ||
          other.y < shift.y - 0.5 ||
          (Math.abs(other.y - shift.y) <= 0.5 && dy > shift.dy)
        ) {
          shift = { y: other.y, dy };
        }
      }
    }
    if (!shift) return;
    for (const id of ids) {
      const pos = positions.get(id);
      if (pos && pos.y >= shift.y - 0.5) pos.y += shift.dy;
    }
  }
}

function occupiedHeight(ctx: Ctx, positions: Map<string, Pos>): number {
  let height = 0;
  for (const [id, pos] of positions) {
    height = Math.max(
      height,
      pos.y + sizeOf(ctx, id).height + columnDepth(ctx, id),
    );
  }
  return height;
}

function layoutFlow(ctx: Ctx, containerId: string | undefined) {
  const universe = new Set(
    directChildren(ctx, containerId)
      .filter(
        (node) =>
          ctx.reposition.has(node.id) &&
          !isNote(node) &&
          !isPlaceholder(node) &&
          !ctx.attachmentTargets.has(node.id),
      )
      .map((node) => node.id),
  );
  if (universe.size === 0) return;

  const edges = ctx.flowEdges.filter(
    (edge) => universe.has(edge.source) && universe.has(edge.target),
  );
  const depth = new Map<string, number>();
  for (const id of universe) depth.set(id, 0);
  for (let pass = 0; pass < universe.size; pass += 1) {
    let changed = false;
    for (const edge of edges) {
      const next = (depth.get(edge.source) ?? 0) + 1;
      if (next > (depth.get(edge.target) ?? 0)) {
        depth.set(edge.target, next);
        changed = true;
      }
    }
    if (!changed) break;
  }

  const blocks = new Map<string, Block>();
  const cardSize = (id: string): Size =>
    ctx.size.get(id) ?? { width: DefaultWidth, height: DefaultHeight };

  const switches = [...universe]
    .filter((id) => FanoutLabels.has(labelOf(ctx.byId.get(id))))
    .sort((a, b) => {
      const delta = (depth.get(b) ?? 0) - (depth.get(a) ?? 0);
      if (delta !== 0) return delta;
      return a.localeCompare(b);
    });

  const building = new Set<string>();

  const insideDeeper = (id: string, except?: string): string | undefined => {
    let owner: string | undefined;
    let ownerDepth = -1;
    for (const [switchId, block] of blocks) {
      if (switchId === except || switchId === id) continue;
      if (!block.positions.has(id)) continue;
      const nextDepth = depth.get(switchId) ?? 0;
      if (nextDepth >= ownerDepth) {
        owner = switchId;
        ownerDepth = nextDepth;
      }
    }
    return owner;
  };

  const layoutSwitch = (switchId: string) => {
    if (blocks.has(switchId) || building.has(switchId)) return;
    building.add(switchId);
    const claimed = new Set<string>();

    const grouped = new Map<string, string[]>();
    for (const edge of edges) {
      if (edge.source !== switchId) continue;
      const list = grouped.get(edge.sourceHandle) ?? [];
      if (!list.includes(edge.target)) list.push(edge.target);
      grouped.set(edge.sourceHandle, list);
    }

    const handles = [...grouped.entries()]
      .map(([id, targets]) => ({
        id,
        targets,
        y: Math.min(
          ...targets.map((target) => ctx.original.get(target)?.y ?? 0),
        ),
      }))
      .sort((a, b) => compareHandles(ctx, switchId, a, b));

    const directHandle = new Map<string, string>();
    for (const handle of handles) {
      for (const target of handle.targets) {
        if (!directHandle.has(target)) directHandle.set(target, handle.id);
      }
    }
    const ownedByHandle = (id: string, handleId: string) => {
      const owner = directHandle.get(id);
      return owner === undefined || owner === handleId;
    };

    const resolve = (id: string): string | null => {
      if (!id || id === switchId || claimed.has(id)) return null;
      if (blocks.has(id)) return id;
      const owner = insideDeeper(id, switchId);
      if (owner) {
        const ownHandle = directHandle.get(id);
        const nestedHandle = directHandle.get(owner);
        // This switch reaches the card on a different handle from the nested
        // switch. Place the card in its own band instead of inside that block.
        if (
          ownHandle &&
          nestedHandle &&
          ownHandle !== nestedHandle &&
          !claimed.has(id)
        ) {
          return id;
        }
        // A nested block already placed by another handle does not own a
        // direct target that was filtered out of that placement.
        if (claimed.has(owner) && directHandle.has(id) && !claimed.has(id)) {
          return id;
        }
        return claimed.has(owner) ? null : owner;
      }
      if (!universe.has(id)) return null;
      return id;
    };

    const blockForHandle = (
      blockId: string,
      handleId: string,
    ): Block | undefined => {
      const block = blocks.get(blockId);
      if (!block) return undefined;
      let conflict = false;
      for (const memberId of block.positions.keys()) {
        if (memberId !== blockId && !ownedByHandle(memberId, handleId)) {
          conflict = true;
          break;
        }
      }
      if (!conflict) return block;
      const positions = new Map<string, Pos>();
      for (const [memberId, pos] of block.positions) {
        if (memberId !== blockId && !ownedByHandle(memberId, handleId)) {
          continue;
        }
        positions.set(memberId, pos);
      }
      let width = 0;
      let height = 0;
      for (const [memberId, pos] of positions) {
        const size = cardSize(memberId);
        width = Math.max(width, pos.x + size.width / 2);
        height = Math.max(height, pos.y + size.height);
      }
      return { width, height, positions };
    };

    const membersFrom = (handleId: string, roots: string[]): string[] => {
      const members = new Set<string>();
      const queue = roots.flatMap((root) => {
        if (!ownedByHandle(root, handleId)) return [];
        const resolved = resolve(root);
        if (!resolved || !ownedByHandle(resolved, handleId)) return [];
        return [resolved];
      });
      while (queue.length > 0) {
        const id = queue.shift() as string;
        if (members.has(id) || id === switchId) continue;
        members.add(id);
        const contained = blocks.get(id);
        for (const edge of edges) {
          const sourceIn =
            edge.source === id ||
            (contained?.positions.has(edge.source) ?? false);
          if (!sourceIn) continue;
          const targetIn =
            edge.target === id ||
            (contained?.positions.has(edge.target) ?? false);
          if (contained && targetIn) continue;
          if (!ownedByHandle(edge.target, handleId)) continue;
          const next = resolve(edge.target);
          if (!next || members.has(next) || !ownedByHandle(next, handleId)) {
            continue;
          }
          queue.push(next);
        }
      }
      return [...members];
    };

    const reachableFrom = (roots: string[]): string[] => {
      const members = new Set<string>();
      const queue = roots.flatMap((root) => {
        const resolved = resolve(root);
        return resolved ? [resolved] : [];
      });
      while (queue.length > 0) {
        const id = queue.shift() as string;
        if (members.has(id) || id === switchId) continue;
        members.add(id);
        const contained = blocks.get(id);
        for (const edge of edges) {
          const sourceIn =
            edge.source === id ||
            (contained?.positions.has(edge.source) ?? false);
          if (!sourceIn) continue;
          const targetIn =
            edge.target === id ||
            (contained?.positions.has(edge.target) ?? false);
          if (contained && targetIn) continue;
          const next = resolve(edge.target);
          if (!next || members.has(next)) continue;
          queue.push(next);
        }
      }
      return [...members];
    };

    let cursor = 0;
    let maxBandWidth = 0;
    const placed: Array<{ block: Block; top: number }> = [];
    for (const handle of handles) {
      for (const target of handle.targets) {
        if (
          FanoutLabels.has(labelOf(ctx.byId.get(target))) &&
          target !== switchId
        ) {
          layoutSwitch(target);
        }
      }
    }
    const reachCount = new Map<string, number>();
    const reached = new Set<string>();
    for (const handle of handles) {
      for (const id of reachableFrom(handle.targets)) {
        reachCount.set(id, (reachCount.get(id) ?? 0) + 1);
        reached.add(id);
      }
    }
    const ancestors = new Set<string>();
    const ancestorStack = [switchId];
    while (ancestorStack.length > 0) {
      const current = ancestorStack.pop() as string;
      for (const edge of edges) {
        if (edge.target !== current || ancestors.has(edge.source)) continue;
        ancestors.add(edge.source);
        ancestorStack.push(edge.source);
      }
    }
    const ownedHere = (id: string) => {
      for (const edge of edges) {
        if (edge.target !== id || edge.source === switchId) continue;
        if (reached.has(edge.source) || ancestors.has(edge.source)) continue;
        const owner = resolve(edge.source);
        if (owner && reached.has(owner)) continue;
        return false;
      }
      return true;
    };
    const owned = new Set([...reached].filter((id) => ownedHere(id)));
    const pending = [...reached].filter((id) => !owned.has(id));
    while (pending.length > 0) {
      const id = pending.pop() as string;
      const contained = blocks.get(id);
      for (const edge of edges) {
        const sourceIn =
          edge.source === id ||
          (contained?.positions.has(edge.source) ?? false);
        if (!sourceIn) continue;
        const next = resolve(edge.target);
        if (!next || !owned.has(next)) continue;
        owned.delete(next);
        pending.push(next);
      }
    }
    const joins = new Set(
      [...reachCount.entries()]
        .filter(([id, count]) => count >= 2 && owned.has(id))
        .map(([id]) => id),
    );
    for (const handle of handles) {
      const members = membersFrom(handle.id, handle.targets).filter(
        (id) => !claimed.has(id) && !joins.has(id) && owned.has(id),
      );
      if (members.length === 0) continue;
      const bandBlocks = new Map<string, Block>();
      for (const blockId of blocks.keys()) {
        const filtered = blockForHandle(blockId, handle.id);
        if (filtered) bandBlocks.set(blockId, filtered);
      }
      const band = layoutWithDagre(members, edges, cardSize, bandBlocks);
      separateAttachmentColumns(ctx, band.positions);
      band.height = occupiedHeight(ctx, band.positions);
      for (const id of band.positions.keys()) claimed.add(id);
      placed.push({ block: band, top: cursor });
      maxBandWidth = Math.max(maxBandWidth, band.width);
      cursor += band.height + NodeGap;
    }
    if (placed.length > 0) cursor -= NodeGap;
    maxBandWidth = 0;
    for (const band of placed) {
      maxBandWidth = Math.max(maxBandWidth, band.block.width);
    }

    const switchSize = cardSize(switchId);
    const stackHeight = Math.max(cursor, switchSize.height);
    const positions = new Map<string, Pos>();
    positions.set(switchId, {
      x: switchSize.width / 2,
      y: Math.max(0, (stackHeight - switchSize.height) / 2),
    });
    const bandLeft = switchSize.width + (maxBandWidth > 0 ? RankGap : 0);
    for (const band of placed) {
      for (const [id, pos] of band.block.positions) {
        positions.set(id, { x: bandLeft + pos.x, y: band.top + pos.y });
      }
    }
    separateAttachmentColumns(ctx, positions);
    if (joins.size > 0) {
      const joinLeft =
        switchSize.width +
        (maxBandWidth > 0 ? RankGap + maxBandWidth : 0) +
        RankGap;
      const joinIds = [...joins];
      const joinBlock = layoutWithDagre(joinIds, edges, cardSize, blocks);
      const predYs: number[] = [];
      let localJoinY = 0;
      let joinCount = 0;
      for (const id of joinIds) {
        const local = joinBlock.positions.get(id);
        if (local) {
          localJoinY += local.y;
          joinCount += 1;
        }
        for (const edge of edges) {
          if (edge.target !== id) continue;
          const pred = positions.get(edge.source);
          if (pred) predYs.push(pred.y);
        }
      }
      const joinSize = cardSize(joinIds[0] ?? switchId);
      const desiredY =
        predYs.length > 0
          ? Math.max(
              predYs.reduce((sum, value) => sum + value, 0) / predYs.length,
              Math.max(...predYs),
            )
          : Math.max(0, (stackHeight - joinSize.height) / 2);
      const currentY = joinCount > 0 ? localJoinY / joinCount : 0;
      const dy = desiredY - currentY;
      for (const [id, local] of joinBlock.positions) {
        positions.set(id, {
          x: joinLeft + local.x,
          y: local.y + dy,
        });
        claimed.add(id);
      }
    }
    let blockWidth =
      switchSize.width + (maxBandWidth > 0 ? RankGap + maxBandWidth : 0);
    for (const id of claimed) {
      if (id === switchId) continue;
      const pos = positions.get(id);
      const size = blocks.get(id) ?? cardSize(id);
      if (pos) blockWidth = Math.max(blockWidth, pos.x + size.width / 2);
    }
    blocks.set(switchId, {
      width: blockWidth,
      height: Math.max(stackHeight, occupiedHeight(ctx, positions)),
      positions,
    });
    building.delete(switchId);
  };

  for (const switchId of switches) layoutSwitch(switchId);

  const insideAnother = (id: string) => {
    for (const [switchId, block] of blocks) {
      if (switchId !== id && block.positions.has(id)) return true;
    }
    return false;
  };

  const representative = (id: string): string | null => {
    let current = id;
    const seen = new Set<string>();
    while (!seen.has(current)) {
      seen.add(current);
      if (
        !insideAnother(current) &&
        (universe.has(current) || blocks.has(current))
      ) {
        return current;
      }
      let owner: string | undefined;
      let ownerDepth = -1;
      for (const [switchId, block] of blocks) {
        if (switchId === current) continue;
        if (!block.positions.has(current)) continue;
        const nextDepth = depth.get(switchId) ?? 0;
        if (nextDepth >= ownerDepth) {
          owner = switchId;
          ownerDepth = nextDepth;
        }
      }
      if (!owner) return null;
      current = owner;
    }
    return null;
  };

  const reps = [...universe].filter((id) => !insideAnother(id));
  const repEdges: Array<{ source: string; target: string }> = [];
  const seen = new Set<string>();
  for (const edge of edges) {
    const source = representative(edge.source);
    const target = representative(edge.target);
    if (!source || !target || source === target) continue;
    const key = `${source}->${target}`;
    if (seen.has(key)) continue;
    seen.add(key);
    repEdges.push({ source, target });
  }

  const laid = layoutWithDagre(reps, repEdges, cardSize, blocks);
  separateAttachmentColumns(ctx, laid.positions);
  if (laid.positions.size === 0) return;

  let oldLeft = Infinity;
  let oldTop = Infinity;
  for (const id of laid.positions.keys()) {
    const pos = ctx.pos.get(id);
    const size = cardSize(id);
    if (!pos) continue;
    oldLeft = Math.min(oldLeft, pos.x - size.width / 2);
    oldTop = Math.min(oldTop, pos.y);
  }
  if (!Number.isFinite(oldLeft) || !Number.isFinite(oldTop)) return;

  for (const [id, pos] of laid.positions) {
    ctx.pos.set(id, { x: oldLeft + pos.x, y: oldTop + pos.y });
  }
}

function compareAttachments(ctx: Ctx, a: FlowEdge, b: FlowEdge): number {
  const ya = ctx.handleY?.(a.source, a.sourceHandle);
  const yb = ctx.handleY?.(b.source, b.sourceHandle);
  const aOk = typeof ya === 'number' && Number.isFinite(ya);
  const bOk = typeof yb === 'number' && Number.isFinite(yb);
  if (aOk && bOk && ya !== yb) return (ya as number) - (yb as number);
  const handleCmp = a.sourceHandle.localeCompare(b.sourceHandle);
  if (handleCmp !== 0) return handleCmp;
  const yCmp =
    (ctx.original.get(a.target)?.y ?? 0) - (ctx.original.get(b.target)?.y ?? 0);
  if (yCmp !== 0) return yCmp;
  return a.target.localeCompare(b.target);
}

function placeColumn(
  ctx: Ctx,
  sourceId: string,
  seen = new Set<string>(),
): number {
  const source = absPoint(ctx, sourceId, ctx.pos, ctx.size);
  const sourceSize = ctx.size.get(sourceId) ?? {
    width: DefaultWidth,
    height: DefaultHeight,
  };
  if (seen.has(sourceId)) return source.y + sourceSize.height;
  seen.add(sourceId);
  let bottom = source.y + sourceSize.height;
  const kids = ctx.attachmentEdges
    .filter(
      (edge) => edge.source === sourceId && ctx.reposition.has(edge.target),
    )
    .sort((a, b) => compareAttachments(ctx, a, b));
  for (const edge of kids) {
    const childSize = ctx.size.get(edge.target) ?? {
      width: DefaultWidth,
      height: DefaultHeight,
    };
    const top = bottom + NodeGap;
    setAbs(ctx, edge.target, source.x, top);
    const childBottom = placeColumn(ctx, edge.target, seen);
    bottom = Math.max(top + childSize.height, childBottom);
  }
  return bottom;
}

function placeAttachments(ctx: Ctx) {
  for (const node of ctx.list) {
    if (isNote(node) || isPlaceholder(node)) continue;
    if (ctx.attachmentTargets.has(node.id)) continue;
    placeColumn(ctx, node.id);
  }
}

function childrenFit(ctx: Ctx, frameId: string): boolean {
  const frame = ctx.size.get(frameId);
  if (!frame) return true;
  for (const child of ctx.children.get(frameId) ?? []) {
    if (
      !ctx.reposition.has(child.id) ||
      isNote(child) ||
      isPlaceholder(child)
    ) {
      continue;
    }
    const pos = ctx.pos.get(child.id);
    const size = ctx.size.get(child.id);
    if (!pos || !size) continue;
    const left = pos.x - size.width / 2;
    const right = pos.x + size.width / 2;
    const bottom = pos.y + size.height;
    if (
      left < -0.5 ||
      pos.y < -0.5 ||
      right > frame.width + 0.5 ||
      bottom > frame.height + 0.5
    ) {
      return false;
    }
  }
  return true;
}

function predictedAttachmentPos(
  ctx: Ctx,
  id: string,
  seen = new Set<string>(),
): Pos | null {
  if (seen.has(id)) return null;
  if (!ctx.attachmentTargets.has(id) || !ctx.reposition.has(id)) return null;
  const edge = ctx.attachmentEdges.find((item) => item.target === id);
  if (!edge) return null;
  seen.add(id);
  const sourcePos =
    predictedAttachmentPos(ctx, edge.source, seen) ?? ctx.pos.get(edge.source);
  const sourceSize = ctx.size.get(edge.source);
  if (!sourcePos || !sourceSize) return null;
  const kids = ctx.attachmentEdges
    .filter(
      (item) => item.source === edge.source && ctx.reposition.has(item.target),
    )
    .sort((a, b) => compareAttachments(ctx, a, b));
  let cursor = sourcePos.y + sourceSize.height;
  for (const kid of kids) {
    const top = cursor + NodeGap;
    if (kid.target === id) return { x: sourcePos.x, y: top };
    cursor = predictedColumnBottom(
      ctx,
      kid.target,
      { x: sourcePos.x, y: top },
      new Set(seen),
    );
  }
  return null;
}

function predictedColumnBottom(
  ctx: Ctx,
  sourceId: string,
  sourcePos: Pos,
  seen: Set<string>,
): number {
  const sourceSize = sizeOf(ctx, sourceId);
  if (seen.has(sourceId)) return sourcePos.y + sourceSize.height;
  seen.add(sourceId);
  let bottom = sourcePos.y + sourceSize.height;
  const kids = ctx.attachmentEdges
    .filter(
      (item) => item.source === sourceId && ctx.reposition.has(item.target),
    )
    .sort((a, b) => compareAttachments(ctx, a, b));
  for (const kid of kids) {
    const top = bottom + NodeGap;
    const childBottom = predictedColumnBottom(
      ctx,
      kid.target,
      { x: sourcePos.x, y: top },
      seen,
    );
    bottom = Math.max(top + sizeOf(ctx, kid.target).height, childBottom);
  }
  return bottom;
}

function proposedGrowth(ctx: Ctx, frameId: string): Size | null {
  const children = (ctx.children.get(frameId) ?? []).filter(
    (node) => !isNote(node) && !isPlaceholder(node),
  );
  if (children.length === 0) return null;
  let maxRight = 0;
  let maxBottom = 0;
  for (const child of children) {
    const pos = predictedAttachmentPos(ctx, child.id) ?? ctx.pos.get(child.id);
    const size = ctx.size.get(child.id);
    if (!pos || !size) continue;
    maxRight = Math.max(maxRight, pos.x + size.width / 2);
    maxBottom = Math.max(maxBottom, pos.y + size.height);
  }
  const current = ctx.size.get(frameId);
  if (!current) return null;
  const width = Math.max(current.width, maxRight + FramePad);
  const height = Math.max(current.height, maxBottom + FramePad);
  if (width <= current.width + 0.5 && height <= current.height + 0.5)
    return null;
  return { width, height };
}

function frameRejected(ctx: Ctx, frameId: string, next: Size): boolean {
  const current = ctx.size.get(frameId);
  const pos = ctx.pos.get(frameId);
  if (!current || !pos) return false;
  const origin = absTopLeft(ctx, frameId, ctx.pos, ctx.size);
  const proposed: Box = {
    left: origin.left,
    top: origin.top,
    right: origin.left + next.width,
    bottom: origin.top + next.height,
  };
  const parent = ctx.parentOf.get(frameId);
  for (const sibling of directChildren(ctx, parent)) {
    if (sibling.id === frameId || isNote(sibling)) continue;
    if (ctx.reposition.has(sibling.id)) continue;
    const siblingPos = ctx.pos.get(sibling.id);
    const siblingSize = ctx.size.get(sibling.id);
    if (!siblingPos || !siblingSize) continue;
    const siblingOrigin = absTopLeft(ctx, sibling.id, ctx.pos, ctx.size);
    const siblingBox = boxOf(
      siblingOrigin.left + siblingSize.width / 2,
      siblingOrigin.top,
      siblingSize,
    );
    if (overlaps(proposed, siblingBox)) return true;
  }
  if (parent && isFrame(ctx, parent) && !canResize(ctx, parent)) {
    const parentOrigin = absTopLeft(ctx, parent, ctx.pos, ctx.size);
    const parentSize = ctx.size.get(parent);
    if (!parentSize) return false;
    const parentBox: Box = {
      left: parentOrigin.left,
      top: parentOrigin.top,
      right: parentOrigin.left + parentSize.width,
      bottom: parentOrigin.top + parentSize.height,
    };
    if (!containsBox(parentBox, proposed)) return true;
  }
  return false;
}

function applyFrameSize(ctx: Ctx, frameId: string, next: Size) {
  const current = ctx.size.get(frameId);
  const pos = ctx.pos.get(frameId);
  if (!current || !pos) return;
  const left = pos.x - current.width / 2;
  ctx.pos.set(frameId, { x: left + next.width / 2, y: pos.y });
  ctx.size.set(frameId, next);
}

function takeSnapshot(ctx: Ctx, frameId: string) {
  const positions = new Map<string, Pos>();
  const sizes = new Map<string, Size>();
  for (const id of subtreeIds(ctx, frameId)) {
    const pos = ctx.pos.get(id);
    const size = ctx.size.get(id);
    if (pos) positions.set(id, { ...pos });
    if (size) sizes.set(id, { ...size });
  }
  return { positions, sizes };
}

function restoreSnapshot(
  ctx: Ctx,
  snapshot: { positions: Map<string, Pos>; sizes: Map<string, Size> },
) {
  for (const [id, pos] of snapshot.positions) ctx.pos.set(id, { ...pos });
  for (const [id, size] of snapshot.sizes) ctx.size.set(id, { ...size });
}

function layoutContainer(ctx: Ctx, containerId: string | undefined) {
  const snapshot = containerId ? takeSnapshot(ctx, containerId) : null;
  for (const frame of directChildren(ctx, containerId)) {
    if (!isFrame(ctx, frame.id)) continue;
    if (
      ctx.full ||
      ctx.reposition.has(frame.id) ||
      hasRepositionedDescendant(ctx, frame.id)
    ) {
      layoutContainer(ctx, frame.id);
    }
  }
  layoutFlow(ctx, containerId);
  if (!containerId || !snapshot) return;
  if (!canResize(ctx, containerId)) {
    if (!childrenFit(ctx, containerId)) restoreSnapshot(ctx, snapshot);
    return;
  }
  const growth = proposedGrowth(ctx, containerId);
  if (!growth) return;
  if (frameRejected(ctx, containerId, growth)) {
    restoreSnapshot(ctx, snapshot);
    return;
  }
  applyFrameSize(ctx, containerId, growth);
}

function cardBox(ctx: Ctx, id: string): Box | null {
  const pos = ctx.pos.get(id);
  if (!pos) return null;
  return boxOf(pos.x, pos.y, sizeOf(ctx, id));
}

function followersOf(ctx: Ctx, id: string): string[] {
  const followers: string[] = [];
  const stack = [id];
  const seen = new Set<string>([id]);
  while (stack.length > 0) {
    const current = stack.pop() as string;
    for (const edge of ctx.attachmentEdges) {
      if (edge.source !== current || seen.has(edge.target)) continue;
      if (!ctx.reposition.has(edge.target)) continue;
      seen.add(edge.target);
      followers.push(edge.target);
      stack.push(edge.target);
    }
  }
  return followers;
}

function shiftDown(ctx: Ctx, id: string, dy: number) {
  const pos = ctx.pos.get(id);
  if (pos) pos.y += dy;
  for (const follower of followersOf(ctx, id)) {
    const child = ctx.pos.get(follower);
    if (child) child.y += dy;
  }
}

function columnBoxes(ctx: Ctx, id: string, skip?: Set<string>): Box[] {
  const boxes: Box[] = [];
  if (!skip?.has(id)) {
    const main = cardBox(ctx, id);
    if (main) boxes.push(main);
  }
  for (const follower of followersOf(ctx, id)) {
    if (skip?.has(follower)) continue;
    const box = cardBox(ctx, follower);
    if (box) boxes.push(box);
  }
  return boxes;
}

function pushMovedBelow(
  ctx: Ctx,
  moved: ArrangeNode[],
  stationary: ArrangeNode[],
) {
  const covered = new Set<string>();
  for (const card of moved) {
    for (const follower of followersOf(ctx, card.id)) covered.add(follower);
  }
  const roots = moved.filter((card) => !covered.has(card.id));
  const moving = new Set(moved.map((card) => card.id));
  const obstacles = [...stationary, ...roots];
  const limit = roots.length * Math.max(obstacles.length, 1) + 1;
  for (let pass = 0; pass < limit; pass += 1) {
    let changed = false;
    for (const card of roots) {
      const boxes = columnBoxes(ctx, card.id);
      let dy = 0;
      for (const other of obstacles) {
        if (other.id === card.id) continue;
        const skip = ctx.reposition.has(other.id) ? undefined : moving;
        for (const otherBox of columnBoxes(ctx, other.id, skip)) {
          for (const box of boxes) {
            if (!overlaps(box, otherBox)) continue;
            dy = Math.max(dy, otherBox.bottom + NodeGap - box.top);
          }
        }
      }
      if (dy > 0.5) {
        shiftDown(ctx, card.id, dy);
        changed = true;
      }
    }
    if (!changed) return;
  }
}

function pushRepositionedSiblingsBelow(ctx: Ctx, frameId: string) {
  const frameBox = cardBox(ctx, frameId);
  if (!frameBox) return;
  const parent = ctx.parentOf.get(frameId);
  const siblings = directChildren(ctx, parent).filter(
    (node) =>
      node.id !== frameId &&
      !isNote(node) &&
      !isPlaceholder(node) &&
      ctx.reposition.has(node.id),
  );
  const limit = siblings.length + 1;
  for (let pass = 0; pass < limit; pass += 1) {
    let changed = false;
    for (const sibling of siblings) {
      let dy = 0;
      for (const box of columnBoxes(ctx, sibling.id)) {
        if (!overlaps(frameBox, box)) continue;
        dy = Math.max(dy, frameBox.bottom + NodeGap - box.top);
      }
      if (dy > 0.5) {
        shiftDown(ctx, sibling.id, dy);
        changed = true;
      }
    }
    if (!changed) break;
  }
  const stationary = directChildren(ctx, parent).filter(
    (node) =>
      node.id !== frameId &&
      !isNote(node) &&
      !isPlaceholder(node) &&
      !ctx.reposition.has(node.id),
  );
  if (siblings.length > 0 && (siblings.length > 1 || stationary.length > 0)) {
    pushMovedBelow(ctx, siblings, stationary);
  }
}

function clearStationaryOverlaps(ctx: Ctx) {
  const groups = new Map<string, ArrangeNode[]>();
  for (const node of ctx.list) {
    if (isNote(node) || isPlaceholder(node)) continue;
    const parent = containerOf(node) ?? '';
    const list = groups.get(parent) ?? [];
    list.push(node);
    groups.set(parent, list);
  }
  for (const group of groups.values()) {
    const stationary = group.filter((node) => !ctx.reposition.has(node.id));
    const moved = group.filter((node) => ctx.reposition.has(node.id));
    if (stationary.length === 0 || moved.length === 0) continue;
    pushMovedBelow(ctx, moved, stationary);
  }
}

function restoreSubtree(ctx: Ctx, frameId: string) {
  for (const id of subtreeIds(ctx, frameId)) {
    const pos = ctx.original.get(id);
    const size = ctx.originalSize.get(id);
    if (pos) ctx.pos.set(id, { ...pos });
    if (size) ctx.size.set(id, { ...size });
  }
}

function layoutSignature(ctx: Ctx): Map<string, string> {
  const signature = new Map<string, string>();
  for (const node of ctx.list) {
    const pos = ctx.pos.get(node.id);
    const size = ctx.size.get(node.id);
    signature.set(
      node.id,
      `${pos?.x ?? 0}|${pos?.y ?? 0}|${size?.width ?? 0}|${size?.height ?? 0}`,
    );
  }
  return signature;
}

function subtreeChanged(
  ctx: Ctx,
  frameId: string,
  before: Map<string, string>,
): boolean {
  for (const id of subtreeIds(ctx, frameId)) {
    const pos = ctx.pos.get(id);
    const size = ctx.size.get(id);
    const next = `${pos?.x ?? 0}|${pos?.y ?? 0}|${size?.width ?? 0}|${size?.height ?? 0}`;
    if (before.get(id) !== next) return true;
  }
  return false;
}

function refitFrames(ctx: Ctx, before: Map<string, string>) {
  const frames: string[] = [];
  const walk = (containerId: string | undefined) => {
    for (const node of directChildren(ctx, containerId)) {
      if (!isFrame(ctx, node.id)) continue;
      walk(node.id);
      frames.push(node.id);
    }
  };
  walk(undefined);
  for (const frameId of frames) {
    if (!subtreeChanged(ctx, frameId, before)) continue;
    if (
      !ctx.full &&
      !ctx.reposition.has(frameId) &&
      !hasRepositionedDescendant(ctx, frameId)
    ) {
      continue;
    }
    if (!canResize(ctx, frameId)) {
      if (!childrenFit(ctx, frameId)) restoreSubtree(ctx, frameId);
      continue;
    }
    const growth = proposedGrowth(ctx, frameId);
    if (!growth) {
      if (!childrenFit(ctx, frameId)) restoreSubtree(ctx, frameId);
      continue;
    }
    if (frameRejected(ctx, frameId, growth)) {
      restoreSubtree(ctx, frameId);
      continue;
    }
    applyFrameSize(ctx, frameId, growth);
    pushRepositionedSiblingsBelow(ctx, frameId);
  }
}

function shiftNotes(ctx: Ctx) {
  const cards = ctx.list.filter(
    (node) => !isNote(node) && !isPlaceholder(node),
  );
  for (const note of ctx.list) {
    if (!isNote(note)) continue;
    const noteSize = ctx.originalSize.get(note.id);
    const notePos = ctx.original.get(note.id);
    if (!noteSize || !notePos) continue;
    const noteOrigin = absTopLeft(ctx, note.id, ctx.original, ctx.originalSize);
    const noteBox = boxOf(
      noteOrigin.left + noteSize.width / 2,
      noteOrigin.top,
      noteSize,
    );
    const covered = cards.filter((card) => {
      const size = ctx.originalSize.get(card.id);
      if (!size) return false;
      const origin = absTopLeft(ctx, card.id, ctx.original, ctx.originalSize);
      return containsBox(
        noteBox,
        boxOf(origin.left + size.width / 2, origin.top, size),
      );
    });
    const moved = covered.filter((card) => {
      const before = absPoint(ctx, card.id, ctx.original, ctx.originalSize);
      const after = absPoint(ctx, card.id, ctx.pos, ctx.size);
      return (
        Math.abs(after.x - before.x) > 0.5 || Math.abs(after.y - before.y) > 0.5
      );
    });
    if (moved.length === 0) continue;
    let dx = 0;
    let dy = 0;
    for (const card of moved) {
      const before = absPoint(ctx, card.id, ctx.original, ctx.originalSize);
      const after = absPoint(ctx, card.id, ctx.pos, ctx.size);
      dx += after.x - before.x;
      dy += after.y - before.y;
    }
    dx /= moved.length;
    dy /= moved.length;
    const noteAbs = absPoint(ctx, note.id, ctx.pos, ctx.size);
    setAbs(ctx, note.id, noteAbs.x + dx, noteAbs.y + dy);
  }
}

function withFrameSize(node: ArrangeNode, size: Size | undefined): ArrangeNode {
  if (!size) return node;
  const width = Math.round(size.width);
  const height = Math.round(size.height);
  if (
    Math.abs(width - (node.width ?? width)) < 0.5 &&
    Math.abs(height - (node.height ?? height)) < 0.5 &&
    node.width != null &&
    node.height != null
  ) {
    return node;
  }
  const next: ArrangeNode = { ...node, width, height };
  if (node.measured) {
    next.measured = { ...node.measured, width, height };
  }
  if (
    node.style &&
    (typeof node.style.width === 'number' ||
      typeof node.style.height === 'number')
  ) {
    next.style = { ...node.style, width, height };
  }
  return next;
}

export function arrangeCanvas<T extends ArrangeNode>(
  nodes: readonly T[],
  edges: readonly ArrangeEdge[],
  options?: ArrangeCanvasOptions,
): T[] {
  const ctx: Ctx = {
    list: nodes as ArrangeNode[],
    byId: new Map(nodes.map((node) => [node.id, node])),
    parentOf: new Map(nodes.map((node) => [node.id, containerOf(node)])),
    children: new Map(),
    pos: new Map(),
    original: new Map(),
    size: new Map(),
    originalSize: new Map(),
    reposition: new Set(),
    full: true,
    attachmentTargets: new Set(),
    flowEdges: [],
    attachmentEdges: [],
    handleY: options?.handleY,
  };

  for (const node of nodes) {
    const pos = { x: node.position?.x ?? 0, y: node.position?.y ?? 0 };
    const size = nodeSize(node);
    ctx.pos.set(node.id, { ...pos });
    ctx.original.set(node.id, { ...pos });
    ctx.size.set(node.id, { ...size });
    ctx.originalSize.set(node.id, { ...size });
    const parent = containerOf(node);
    if (!parent) continue;
    const list = ctx.children.get(parent) ?? [];
    list.push(node);
    ctx.children.set(parent, list);
  }

  for (const edge of edges) {
    if (!ctx.byId.has(edge.source) || !ctx.byId.has(edge.target)) continue;
    const sourceNode = ctx.byId.get(edge.source);
    const targetNode = ctx.byId.get(edge.target);
    if (!sourceNode || !targetNode) continue;
    if (isNote(sourceNode) || isNote(targetNode)) continue;
    if (isPlaceholder(sourceNode) || isPlaceholder(targetNode)) continue;
    const flowEdge: FlowEdge = {
      source: edge.source,
      target: edge.target,
      sourceHandle: edge.sourceHandle ?? '',
    };
    if (isAttachmentEdge(edge)) {
      ctx.attachmentEdges.push(flowEdge);
      ctx.attachmentTargets.add(edge.target);
    } else {
      ctx.flowEdges.push(flowEdge);
    }
  }

  buildScope(ctx);
  layoutContainer(ctx, undefined);
  const settled = layoutSignature(ctx);
  placeAttachments(ctx);
  clearStationaryOverlaps(ctx);
  refitFrames(ctx, settled);
  shiftNotes(ctx);

  return nodes.map((node) => {
    const nextPos = ctx.pos.get(node.id);
    const origPos = ctx.original.get(node.id);
    const nextSize = ctx.size.get(node.id);
    const origSize = ctx.originalSize.get(node.id);
    let current: ArrangeNode = node;
    if (
      nextPos &&
      origPos &&
      (Math.abs(nextPos.x - origPos.x) > 0.5 ||
        Math.abs(nextPos.y - origPos.y) > 0.5)
    ) {
      current = {
        ...current,
        position: { x: Math.round(nextPos.x), y: Math.round(nextPos.y) },
      };
    }
    if (
      nextSize &&
      origSize &&
      (Math.abs(nextSize.width - origSize.width) > 0.5 ||
        Math.abs(nextSize.height - origSize.height) > 0.5)
    ) {
      current = withFrameSize(current, nextSize);
    }
    return current as T;
  });
}
