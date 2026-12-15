import { NodeHandleId, Operator } from '../../constant';
import {
  arrangeCanvas,
  type ArrangeEdge,
  type ArrangeNode,
} from '../canvas-arrange';

function card(
  id: string,
  label: string,
  x: number,
  y: number,
  extra: Partial<ArrangeNode> = {},
): ArrangeNode {
  const { position, ...rest } = extra;
  return {
    id,
    width: 200,
    height: 100,
    data: { label },
    ...rest,
    position: position ?? { x, y },
  };
}

function edge(
  source: string,
  target: string,
  sourceHandle = 'start',
): ArrangeEdge {
  return { source, target, sourceHandle };
}

function byId(nodes: ArrangeNode[], id: string): ArrangeNode {
  const node = nodes.find((item) => item.id === id);
  if (!node) throw new Error(`missing ${id}`);
  return node;
}

function bottom(node: ArrangeNode): number {
  return node.position.y + (node.height ?? 100);
}

describe('arrangeCanvas', () => {
  it('keeps a deeper switch handle order when Begin fans out in insertion order', () => {
    const nodes = [
      card('begin', Operator.Begin, 100, 0),
      card('switch', Operator.Switch, 400, 0),
      card('b', Operator.Message, 800, 0),
      card('a', Operator.Message, 800, 400),
    ];
    const edges = [
      edge('begin', 'switch'),
      edge('begin', 'b'),
      edge('begin', 'a'),
      edge('switch', 'a', 'upper'),
      edge('switch', 'b', 'lower'),
    ];
    const arranged = arrangeCanvas(nodes, edges, {
      handleY: (_nodeId, handleId) => (handleId === 'upper' ? 10 : 80),
    });
    const a = byId(arranged, 'a');
    const b = byId(arranged, 'b');
    expect(a.position.y).toBeLessThan(b.position.y);
    expect(bottom(a)).toBeLessThanOrEqual(b.position.y);
  });

  it('orders categorize bands by measured handle Y, not handle id', () => {
    const nodes = [
      card('cat', Operator.Categorize, 100, 0),
      card('low', Operator.Message, 500, 0),
      card('high', Operator.Message, 500, 300),
    ];
    const edges = [
      edge('cat', 'high', 'z-handle'),
      edge('cat', 'low', 'a-handle'),
    ];
    const arranged = arrangeCanvas(nodes, edges, {
      handleY: (_nodeId, handleId) => (handleId === 'z-handle' ? 12 : 90),
    });
    expect(byId(arranged, 'high').position.y).toBeLessThan(
      byId(arranged, 'low').position.y,
    );
  });

  it('falls back to source handle id when handleY is absent', () => {
    const nodes = [
      card('switch', Operator.Switch, 100, 0),
      card('second', Operator.Message, 500, 0),
      card('first', Operator.Message, 500, 280),
    ];
    const edges = [
      edge('switch', 'second', 'Case 2'),
      edge('switch', 'first', 'Case 1'),
    ];
    const arranged = arrangeCanvas(nodes, edges);
    expect(byId(arranged, 'first').position.y).toBeLessThan(
      byId(arranged, 'second').position.y,
    );
  });

  it('gives a nested switch band the height of its placed subtree', () => {
    const codes = [1, 2, 3, 4].map((index) =>
      card(`code-${index}`, Operator.Code, 1400, index * 40),
    );
    const nodes = [
      card('outer', Operator.Switch, 100, 0),
      card('inner', Operator.Switch, 500, 0),
      card('a', Operator.Message, 900, 40),
      card('b', Operator.Message, 900, 80),
      card('c', Operator.Message, 500, 160),
      ...codes,
    ];
    const edges = [
      edge('outer', 'inner', 'top'),
      edge('outer', 'a', 'top'),
      edge('outer', 'b', 'top'),
      edge('outer', 'c', 'bottom'),
      ...codes.map((node) => edge('inner', node.id, 'top')),
    ];
    const arranged = arrangeCanvas(nodes, edges, {
      handleY: (nodeId, handleId) => {
        if (handleId === 'top') return 20;
        if (handleId === 'bottom') return 120;
        return nodeId.length;
      },
    });
    const b = byId(arranged, 'b');
    const c = byId(arranged, 'c');
    const codeBottoms = codes.map((node) => bottom(byId(arranged, node.id)));
    const stackBottom = Math.max(...codeBottoms);
    expect(c.position.y).toBeGreaterThanOrEqual(stackBottom);
    expect(bottom(b)).toBeLessThanOrEqual(c.position.y);
    expect(c.position.y).toBeGreaterThan(bottom(byId(arranged, 'inner')));
  });

  it('stacks a sub-agent and its tool under the agent on the full canvas', () => {
    const nodes = [
      card('p', Operator.Agent, 200, 40),
      card('s', Operator.Agent, 900, 700),
      card('t', Operator.Tool, 80, 1100),
    ];
    const edges = [
      edge('p', 's', NodeHandleId.AgentBottom),
      edge('s', 't', NodeHandleId.Tool),
    ];
    const arranged = arrangeCanvas(nodes, edges);
    const p = byId(arranged, 'p');
    const s = byId(arranged, 's');
    const t = byId(arranged, 't');
    expect(s.position.x).toBe(p.position.x);
    expect(s.position.y).toBeGreaterThanOrEqual(bottom(p));
    expect(t.position.x).toBe(s.position.x);
    expect(t.position.y).toBeGreaterThanOrEqual(bottom(s));
    expect(t.position).not.toEqual({ x: 80, y: 1100 });
  });

  it('translates a covering note with its cards and leaves a loose note fixed', () => {
    const nodes = [
      card('begin', Operator.Begin, 100, 100),
      card('card', Operator.Message, 100, 600),
      card('cover', Operator.Note, 100, 540, { width: 360, height: 220 }),
      card('loose', Operator.Note, 2000, 40, { width: 180, height: 120 }),
    ];
    const edges = [edge('begin', 'card')];
    const arranged = arrangeCanvas(nodes, edges);
    const before = byId(nodes, 'card');
    const after = byId(arranged, 'card');
    const cover = byId(arranged, 'cover');
    const loose = byId(arranged, 'loose');
    expect(after.position).not.toEqual(before.position);
    expect(cover.position.x - 100).toBe(after.position.x - before.position.x);
    expect(cover.position.y - 540).toBe(after.position.y - before.position.y);
    expect(loose.position).toEqual({ x: 2000, y: 40 });
  });

  it('arranges two selected cards inside an unselected iteration and leaves the other cards fixed', () => {
    const nodes = [
      card('iter', Operator.Iteration, 500, 0, { width: 900, height: 640 }),
      card('c1', Operator.Message, 400, 80, { parentId: 'iter' }),
      card('c2', Operator.Message, 400, 300, {
        parentId: 'iter',
        selected: true,
      }),
      card('c3', Operator.Message, 400, 500, { parentId: 'iter' }),
      card('outside', Operator.Message, 2000, 20),
    ];
    nodes[1].selected = true;
    const edges = [edge('c2', 'c1')];
    const arranged = arrangeCanvas(nodes, edges);
    const c1 = byId(arranged, 'c1');
    const c2 = byId(arranged, 'c2');
    expect(c2.position.x).toBeLessThan(c1.position.x);
    expect(byId(arranged, 'c3').position).toEqual({ x: 400, y: 500 });
    expect(byId(arranged, 'outside').position).toEqual({ x: 2000, y: 20 });
    expect(byId(arranged, 'iter').position).toEqual({ x: 500, y: 0 });
    expect(byId(arranged, 'iter').width).toBe(900);
  });

  it('drops a selected frame resize and its child moves when the frame would cover a stationary sibling', () => {
    const nodes = [
      card('iter', Operator.Iteration, 150, 0, {
        width: 300,
        height: 220,
        selected: true,
      }),
      card('left', Operator.Message, 150, 40, {
        parentId: 'iter',
        selected: true,
      }),
      card('right', Operator.Message, 150, 80, {
        parentId: 'iter',
        selected: true,
      }),
      card('sibling', Operator.Message, 420, 0),
    ];
    const edges = [edge('left', 'right')];
    const arranged = arrangeCanvas(nodes, edges);
    expect(byId(arranged, 'iter').width).toBe(300);
    expect(byId(arranged, 'iter').position).toEqual({ x: 150, y: 0 });
    expect(byId(arranged, 'left').position).toEqual({ x: 150, y: 40 });
    expect(byId(arranged, 'right').position).toEqual({ x: 150, y: 80 });
    expect(byId(arranged, 'sibling').position).toEqual({ x: 420, y: 0 });
  });

  it('still arranges children of a selected frame when the grown frame stays clear', () => {
    const nodes = [
      card('iter', Operator.Iteration, 700, 0, {
        width: 1400,
        height: 500,
        selected: true,
      }),
      card('left', Operator.Message, 200, 80, {
        parentId: 'iter',
        selected: true,
      }),
      card('right', Operator.Message, 200, 260, {
        parentId: 'iter',
        selected: true,
      }),
    ];
    const edges = [edge('left', 'right')];
    const arranged = arrangeCanvas(nodes, edges);
    expect(byId(arranged, 'left').position.x).toBeLessThan(
      byId(arranged, 'right').position.x,
    );
    expect(byId(arranged, 'right').position).not.toEqual({ x: 200, y: 260 });
  });

  it('drops an inner frame and its children when the fit would exceed a fixed ancestor', () => {
    const nodes = [
      card('outer', Operator.Iteration, 200, 0, { width: 400, height: 400 }),
      card('inner', Operator.Iteration, 150, 40, {
        width: 200,
        height: 200,
        parentId: 'outer',
        selected: true,
      }),
      card('left', Operator.Message, 100, 30, {
        parentId: 'inner',
        selected: true,
      }),
      card('right', Operator.Message, 100, 80, {
        parentId: 'inner',
        selected: true,
      }),
    ];
    const edges = [edge('left', 'right')];
    const arranged = arrangeCanvas(nodes, edges);
    expect(byId(arranged, 'inner').width).toBe(200);
    expect(byId(arranged, 'inner').position).toEqual({ x: 150, y: 40 });
    expect(byId(arranged, 'left').position).toEqual({ x: 100, y: 30 });
    expect(byId(arranged, 'right').position).toEqual({ x: 100, y: 80 });
    expect(byId(arranged, 'outer').width).toBe(400);
    expect(byId(arranged, 'outer').position).toEqual({ x: 200, y: 0 });
  });

  it('arranges the whole canvas when a single card is selected', () => {
    const nodes = [
      card('begin', Operator.Begin, 100, 0, { selected: true }),
      card('next', Operator.Message, 100, 500),
    ];
    const edges = [edge('begin', 'next')];
    const arranged = arrangeCanvas(nodes, edges);
    const next = byId(arranged, 'next');
    expect(next.position.x).toBeGreaterThan(byId(arranged, 'begin').position.x);
    expect(next.position.y).toBeLessThan(200);
    expect(next.position).not.toEqual({ x: 100, y: 500 });
  });

  it('does not move an unselected third card when two cards in a chain are selected', () => {
    const nodes = [
      card('a', Operator.Message, 100, 0, { selected: true }),
      card('b', Operator.Message, 100, 320, { selected: true }),
      card('c', Operator.Message, 900, 40),
    ];
    const edges = [edge('a', 'b'), edge('b', 'c')];
    const arranged = arrangeCanvas(nodes, edges);
    expect(byId(arranged, 'a').position.x).toBeLessThan(
      byId(arranged, 'b').position.x,
    );
    expect(byId(arranged, 'c').position).toEqual({ x: 900, y: 40 });
  });
});
