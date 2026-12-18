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
