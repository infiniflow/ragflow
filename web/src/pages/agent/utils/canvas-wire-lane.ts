type Point = { x: number; y: number };
type Box = { x: number; y: number; width: number; height: number };

const PAD = 8;
const GAP = 28;

function crossesHorizontal(y: number, x1: number, x2: number, box: Box) {
  const left = Math.min(x1, x2) + PAD;
  const right = Math.max(x1, x2) - PAD;
  if (right - left < 8) return false;
  return (
    y > box.y + PAD &&
    y < box.y + box.height - PAD &&
    box.x < right &&
    box.x + box.width > left
  );
}

function crossesVertical(x: number, y1: number, y2: number, box: Box) {
  const top = Math.min(y1, y2) + PAD;
  const bottom = Math.max(y1, y2) - PAD;
  if (bottom - top < 8) return false;
  return (
    x > box.x + PAD &&
    x < box.x + box.width - PAD &&
    box.y < bottom &&
    box.y + box.height > top
  );
}

export function wireCrossesNode(
  source: Point,
  target: Point,
  boxes: Box[],
): boolean {
  const midY = (source.y + target.y) / 2;
  const midX = (source.x + target.x) / 2;
  return boxes.some(
    (box) =>
      crossesHorizontal(source.y, source.x, target.x, box) ||
      crossesHorizontal(target.y, source.x, target.x, box) ||
      crossesHorizontal(midY, source.x, target.x, box) ||
      crossesVertical(source.x, source.y, target.y, box) ||
      crossesVertical(target.x, source.y, target.y, box) ||
      crossesVertical(midX, source.y, target.y, box),
  );
}

function rounded(points: Point[]): {
  path: string;
  labelX: number;
  labelY: number;
} {
  const radius = 14;
  let path = `M${points[0].x},${points[0].y}`;
  for (let index = 1; index < points.length - 1; index += 1) {
    const prev = points[index - 1];
    const current = points[index];
    const next = points[index + 1];
    const inX = current.x - prev.x;
    const inY = current.y - prev.y;
    const outX = next.x - current.x;
    const outY = next.y - current.y;
    const inLen = Math.hypot(inX, inY) || 1;
    const outLen = Math.hypot(outX, outY) || 1;
    const trim = Math.min(radius, inLen / 2, outLen / 2);
    path += `L${current.x - (inX / inLen) * trim},${current.y - (inY / inLen) * trim}Q${current.x},${current.y} ${current.x + (outX / outLen) * trim},${current.y + (outY / outLen) * trim}`;
  }
  const last = points[points.length - 1];
  path += `L${last.x},${last.y}`;
  const mid = points[Math.floor(points.length / 2)];
  return { path, labelX: mid.x, labelY: mid.y };
}

export function describeClearPath(
  source: Point,
  target: Point,
  boxes: Box[],
  jogX: number,
): { path: string; labelX: number; labelY: number } {
  const dx = target.x - source.x;
  const dy = target.y - source.y;
  const mostlyVertical = Math.abs(dx) + 40 < Math.abs(dy);
  if (mostlyVertical) {
    const blockers = boxes.filter(
      (box) =>
        crossesVertical(source.x, source.y, target.y, box) ||
        crossesVertical(target.x, source.y, target.y, box) ||
        crossesVertical((source.x + target.x) / 2, source.y, target.y, box),
    );
    if (blockers.length > 0) {
      const left = Math.min(...blockers.map((box) => box.x)) - GAP;
      const right = Math.max(...blockers.map((box) => box.x + box.width)) + GAP;
      const midX = (source.x + target.x) / 2;
      const lane =
        Math.abs(left - midX) <= Math.abs(right - midX) ? left : right;
      const down = dy >= 0 ? 1 : -1;
      const y1 = source.y + down * GAP;
      const y2 = target.y - down * GAP;
      return rounded([
        source,
        { x: source.x, y: y1 },
        { x: lane, y: y1 },
        { x: lane, y: y2 },
        { x: target.x, y: y2 },
        target,
      ]);
    }
  }

  const blockers = boxes.filter(
    (box) =>
      crossesHorizontal(source.y, source.x, target.x, box) ||
      crossesHorizontal(target.y, source.x, target.x, box) ||
      crossesHorizontal((source.y + target.y) / 2, source.x, target.x, box),
  );
  if (blockers.length > 0) {
    const above = Math.min(...blockers.map((box) => box.y)) - GAP;
    const below = Math.max(...blockers.map((box) => box.y + box.height)) + GAP;
    const mid = (source.y + target.y) / 2;
    const lane = Math.abs(above - mid) <= Math.abs(below - mid) ? above : below;
    const sign = dx >= 0 ? 1 : -1;
    const out = Math.min(48, Math.max(24, Math.abs(dx) * 0.08));
    const x1 = source.x + sign * out;
    const x2 = target.x - sign * out;
    return rounded([
      source,
      { x: x1, y: source.y },
      { x: x1, y: lane },
      { x: x2, y: lane },
      { x: x2, y: target.y },
      target,
    ]);
  }

  return rounded([
    source,
    { x: jogX, y: source.y },
    { x: jogX, y: target.y },
    target,
  ]);
}
