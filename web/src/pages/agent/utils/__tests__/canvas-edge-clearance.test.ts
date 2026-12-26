import { Position } from '@xyflow/react';
import {
  pathPointsHitBoxes,
  pointsAroundCards,
  type ClearanceNode,
} from '../canvas-edge-clearance';

function card(
  id: string,
  x: number,
  y: number,
  width = 200,
  height = 80,
): ClearanceNode {
  return {
    id,
    position: { x, y },
    width,
    height,
  };
}

describe('pointsAroundCards', () => {
  it('bends a curve that would cut through the card between its ends', () => {
    const nodes = [
      card('source', 100, 0),
      card('block', 360, 0),
      card('target', 620, 0),
    ];
    const points = pointsAroundCards({
      sourceX: 200,
      sourceY: 40,
      targetX: 520,
      targetY: 40,
      sourcePosition: Position.Right,
      targetPosition: Position.Left,
      sourceId: 'source',
      targetId: 'target',
      nodes,
    });
    expect(points).not.toBeNull();
    expect(
      pathPointsHitBoxes(points ?? [], [
        { left: 260, top: 0, right: 460, bottom: 80 },
      ]),
    ).toBe(false);
    expect(points?.[0]).toEqual({ x: 200, y: 40 });
    expect(points?.[points.length - 1]).toEqual({ x: 520, y: 40 });
  });

  it('separates two routes that would share one corridor', () => {
    const nodes = [
      card('source', 100, 40, 200, 80),
      card('block', 360, 0, 200, 200),
      card('upper', 700, 0, 200, 40),
      card('lower', 700, 160, 200, 40),
    ];
    const edges = [
      { id: 'a-edge', source: 'source', target: 'upper' },
      { id: 'b-edge', source: 'source', target: 'lower' },
    ];
    const shared = {
      sourcePosition: Position.Right,
      targetPosition: Position.Left,
      sourceId: 'source',
      nodes,
      edges,
    };
    const upper = pointsAroundCards({
      ...shared,
      sourceX: 200,
      sourceY: 80,
      targetX: 600,
      targetY: 20,
      targetId: 'upper',
      edgeId: 'a-edge',
    });
    const lower = pointsAroundCards({
      ...shared,
      sourceX: 200,
      sourceY: 80,
      targetX: 600,
      targetY: 180,
      targetId: 'lower',
      edgeId: 'b-edge',
    });
    expect(upper).not.toBeNull();
    expect(lower).not.toBeNull();
    let sharedLength = 0;
    for (let a = 1; a < (upper?.length ?? 0); a += 1) {
      for (let b = 1; b < (lower?.length ?? 0); b += 1) {
        const a1 = upper![a - 1];
        const a2 = upper![a];
        const b1 = lower![b - 1];
        const b2 = lower![b];
        if (Math.abs(a1.y - a2.y) < 0.6 && Math.abs(b1.y - b2.y) < 0.6) {
          if (Math.abs(a1.y - b1.y) < 1.5) {
            const overlap = Math.max(
              0,
              Math.min(Math.max(a1.x, a2.x), Math.max(b1.x, b2.x)) -
                Math.max(Math.min(a1.x, a2.x), Math.min(b1.x, b2.x)),
            );
            if (overlap > 12) sharedLength += overlap;
          }
        }
      }
    }
    expect(sharedLength).toBeLessThan(8);
  });

  it('reroutes a curve whose start sits outside the card it crosses', () => {
    const nodes = [
      card('source', 100, 200, 200, 80),
      card('block', 360, 40, 200, 80),
      card('target', 700, 0, 200, 40),
    ];
    const points = pointsAroundCards({
      sourceX: 200,
      sourceY: 240,
      targetX: 600,
      targetY: 20,
      sourcePosition: Position.Right,
      targetPosition: Position.Left,
      sourceId: 'source',
      targetId: 'target',
      nodes,
    });
    expect(points).not.toBeNull();
    expect(
      pathPointsHitBoxes(points ?? [], [
        { left: 260, top: 40, right: 460, bottom: 120 },
      ]),
    ).toBe(false);
  });

  it('keeps a clear curve as a curve', () => {
    const nodes = [card('source', 100, 0), card('target', 620, 200)];
    const points = pointsAroundCards({
      sourceX: 200,
      sourceY: 40,
      targetX: 520,
      targetY: 240,
      sourcePosition: Position.Right,
      targetPosition: Position.Left,
      sourceId: 'source',
      targetId: 'target',
      nodes,
    });
    expect(points).toBeNull();
  });

  it('routes through an open corridor instead of crossing a card', () => {
    const inflate = 10;
    const expanded = [
      { left: -100, top: -100, right: -50, bottom: 100 },
      { left: -50, top: -100, right: 100, bottom: -50 },
      { left: -50, top: 50, right: 100, bottom: 100 },
      { left: 150, top: -50, right: 200, bottom: 50 },
    ];
    const nodes = expanded.map((box, index) => {
      const width = box.right - box.left - inflate * 2;
      const height = box.bottom - box.top - inflate * 2;
      return card(
        `block-${index}`,
        (box.left + box.right) / 2,
        box.top + inflate,
        width,
        height,
      );
    });
    const points = pointsAroundCards({
      sourceX: 0,
      sourceY: 0,
      targetX: 400,
      targetY: 0,
      sourcePosition: Position.Right,
      targetPosition: Position.Left,
      sourceId: 'source',
      targetId: 'target',
      nodes,
    });
    expect(points).not.toBeNull();
    expect(
      pathPointsHitBoxes(points ?? [], [
        { left: 160, top: -40, right: 190, bottom: 40 },
      ]),
    ).toBe(false);
  });

  it('routes around a sibling card inside an iteration frame', () => {
    const nodes: ClearanceNode[] = [
      { id: 'iter', position: { x: 500, y: 0 }, width: 800, height: 400 },
      { ...card('source', 160, 80), parentId: 'iter' },
      { ...card('block', 400, 80), parentId: 'iter' },
      { ...card('target', 640, 80), parentId: 'iter' },
    ];
    const points = pointsAroundCards({
      sourceX: 360,
      sourceY: 120,
      targetX: 640,
      targetY: 120,
      sourcePosition: Position.Right,
      targetPosition: Position.Left,
      sourceId: 'source',
      targetId: 'target',
      nodes,
    });
    expect(points).not.toBeNull();
    expect(
      pathPointsHitBoxes(points ?? [], [
        { left: 410, top: 90, right: 590, bottom: 150 },
      ]),
    ).toBe(false);
  });

  it('does not route through the source or target body', () => {
    const nodes = [
      card('source', 100, 0, 200, 80),
      card('target', -400, 200, 200, 80),
      card('block', -150, 100, 200, 80),
    ];
    const points = pointsAroundCards({
      sourceX: 200,
      sourceY: 40,
      targetX: -500,
      targetY: 240,
      sourcePosition: Position.Right,
      targetPosition: Position.Left,
      sourceId: 'source',
      targetId: 'target',
      nodes,
    });
    expect(points).not.toBeNull();
    expect(
      pathPointsHitBoxes(points ?? [], [
        { left: 8, top: 8, right: 192, bottom: 72 },
        { left: -492, top: 208, right: -308, bottom: 272 },
      ]),
    ).toBe(false);
  });

  it('walks around a tool that the curve would cross', () => {
    const nodes = [
      card('agent', 100, 0, 200, 80),
      card('tool', 275, 90, 250, 80),
      card('next', 700, 195, 200, 50),
    ];
    const points = pointsAroundCards({
      sourceX: 200,
      sourceY: 40,
      targetX: 600,
      targetY: 220,
      sourcePosition: Position.Right,
      targetPosition: Position.Left,
      sourceId: 'agent',
      targetId: 'next',
      nodes,
    });
    expect(points).not.toBeNull();
    expect(
      pathPointsHitBoxes(points ?? [], [
        { left: 150, top: 90, right: 400, bottom: 170 },
      ]),
    ).toBe(false);
  });
});
