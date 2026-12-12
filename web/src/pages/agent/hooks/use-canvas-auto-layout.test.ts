import {
  canvasGraphRevision,
  layoutResultIsCurrent,
} from './use-canvas-auto-layout';

describe('layout result freshness', () => {
  const graph = {
    nodes: [{ id: 'a', position: { x: 1, y: 2 } }],
    edges: [{ id: 'e', source: 'a', target: 'b', sourceHandle: 'start' }],
  };

  it('accepts a result for the same canvas and graph', () => {
    const revision = canvasGraphRevision(graph);
    expect(
      layoutResultIsCurrent(
        { canvasId: 'canvas-1', revision },
        { canvasId: 'canvas-1', revision },
      ),
    ).toBe(true);
  });

  it('rejects a result after a height-only resize', () => {
    const revision = canvasGraphRevision(graph);
    const resized = canvasGraphRevision({
      ...graph,
      nodes: [{ id: 'a', position: { x: 1, y: 2 }, height: 320 }],
    });
    expect(resized).not.toBe(revision);
    expect(
      layoutResultIsCurrent(
        { canvasId: 'canvas-1', revision },
        { canvasId: 'canvas-1', revision: resized },
      ),
    ).toBe(false);
  });

  it('rejects a result after the graph moves or the canvas changes', () => {
    const revision = canvasGraphRevision(graph);
    const moved = canvasGraphRevision({
      ...graph,
      nodes: [{ id: 'a', position: { x: 9, y: 2 } }],
    });
    expect(
      layoutResultIsCurrent(
        { canvasId: 'canvas-1', revision },
        { canvasId: 'canvas-1', revision: moved },
      ),
    ).toBe(false);
    expect(
      layoutResultIsCurrent(
        { canvasId: 'canvas-1', revision },
        { canvasId: 'canvas-2', revision },
      ),
    ).toBe(false);
  });
});
