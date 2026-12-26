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

  it('orders Case 2 before Case 10 when handleY is absent', () => {
    const nodes = [
      card('switch', Operator.Switch, 100, 0),
      ...Array.from({ length: 10 }, (_, index) =>
        card(`n${index + 1}`, Operator.Message, 500, index * 20),
      ),
    ];
    const edges = Array.from({ length: 10 }, (_, index) =>
      edge('switch', `n${index + 1}`, `Case ${index + 1}`),
    );
    const arranged = arrangeCanvas(nodes, edges);
    for (let index = 2; index <= 10; index += 1) {
      expect(byId(arranged, `n${index}`).position.y).toBeGreaterThan(
        byId(arranged, `n${index - 1}`).position.y,
      );
    }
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

  it('places a direct branch target after the other branch that also reaches it', () => {
    const nodes = [
      card('switch', Operator.Switch, 100, 160),
      card('retrieval', Operator.Message, 400, 40),
      card('transform', Operator.Message, 400, 220),
    ];
    const edges = [
      edge('switch', 'retrieval', 'Case 1'),
      edge('switch', 'transform', 'Else'),
      edge('retrieval', 'transform'),
    ];
    const arranged = arrangeCanvas(nodes, edges, {
      handleY: (_nodeId, handleId) => (handleId === 'Case 1' ? 20 : 90),
    });
    expect(byId(arranged, 'transform').position.x).toBeGreaterThan(
      byId(arranged, 'retrieval').position.x,
    );
  });

  it('keeps an externally joined chain out of the switch bands', () => {
    const nodes = [
      card('switch', Operator.Switch, 100, 0),
      card('a', Operator.Message, 400, 0),
      card('u', Operator.Message, 700, 0),
      card('v', Operator.Message, 1000, 0),
      card('b', Operator.Message, 400, 200),
      card('e', Operator.Message, 100, 400),
    ];
    const edges = [
      edge('switch', 'a', 'Case 1'),
      edge('switch', 'b', 'Case 2'),
      edge('a', 'u'),
      edge('u', 'v'),
      edge('e', 'u'),
    ];
    const arranged = arrangeCanvas(nodes, edges, {
      handleY: (_nodeId, handleId) => (handleId === 'Case 1' ? 20 : 80),
    });
    const a = byId(arranged, 'a');
    const u = byId(arranged, 'u');
    const v = byId(arranged, 'v');
    expect(u.position.x).toBeGreaterThan(a.position.x);
    expect(v.position.x).toBeGreaterThan(u.position.x);
  });

  it('moves a nested join descendant with the nested switch', () => {
    const nodes = [
      card('outer', Operator.Switch, 100, 0),
      card('a', Operator.Message, 400, 0),
      card('b', Operator.Message, 400, 200),
      card('inner', Operator.Switch, 700, 80),
      card('x', Operator.Message, 50, -900),
    ];
    const edges = [
      edge('outer', 'a', 'Case 1'),
      edge('outer', 'b', 'Case 2'),
      edge('a', 'inner'),
      edge('b', 'inner'),
      edge('inner', 'x', 'out'),
    ];
    const arranged = arrangeCanvas(nodes, edges, {
      handleY: (_nodeId, handleId) => (handleId === 'Case 2' ? 80 : 20),
    });
    const inner = byId(arranged, 'inner');
    const x = byId(arranged, 'x');
    expect(x.position).not.toEqual({ x: 50, y: -900 });
    expect(x.position.x).toBeGreaterThan(inner.position.x);
  });

  it('keeps two shared targets apart', () => {
    const nodes = [
      card('switch', Operator.Switch, 100, 0),
      card('a', Operator.Message, 400, 0),
      card('b', Operator.Message, 400, 200),
      card('j', Operator.Message, 800, 0),
      card('k', Operator.Message, 800, 200),
    ];
    const edges = [
      edge('switch', 'a', 'Case 1'),
      edge('switch', 'b', 'Case 2'),
      edge('a', 'j'),
      edge('a', 'k'),
      edge('b', 'j'),
      edge('b', 'k'),
    ];
    const arranged = arrangeCanvas(nodes, edges, {
      handleY: (_nodeId, handleId) => (handleId === 'Case 1' ? 20 : 80),
    });
    const j = byId(arranged, 'j');
    const k = byId(arranged, 'k');
    const overlap =
      Math.abs(j.position.x - k.position.x) <
        ((j.width ?? 200) + (k.width ?? 200)) / 2 &&
      j.position.y < k.position.y + (k.height ?? 100) &&
      k.position.y < j.position.y + (j.height ?? 100);
    expect(overlap).toBe(false);
  });

  it('places a shared message after every branch that reaches it', () => {
    const nodes = [
      card('switch', Operator.Switch, 100, 200),
      card('short', Operator.Message, 400, 40),
      card('mid', Operator.Message, 400, 240),
      card('long', Operator.Message, 700, 240),
      card('join', Operator.Message, 1000, 120),
    ];
    const edges = [
      edge('switch', 'short', 'Case 1'),
      edge('switch', 'mid', 'Case 2'),
      edge('short', 'join'),
      edge('mid', 'long'),
      edge('long', 'join'),
    ];
    const arranged = arrangeCanvas(nodes, edges, {
      handleY: (_nodeId, handleId) => (handleId === 'Case 1' ? 20 : 80),
    });
    const join = byId(arranged, 'join');
    expect(join.position.x).toBeGreaterThan(byId(arranged, 'short').position.x);
    expect(join.position.x).toBeGreaterThan(byId(arranged, 'long').position.x);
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

  it('grows a selected frame when arranged children exceed it and stay clear', () => {
    const nodes = [
      card('iter', Operator.Iteration, 700, 0, {
        width: 400,
        height: 160,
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
    const iter = byId(arranged, 'iter');
    const left = byId(arranged, 'left');
    const right = byId(arranged, 'right');
    expect(left.position.x).toBeLessThan(right.position.x);
    expect(right.position).not.toEqual({ x: 200, y: 260 });
    expect(iter.width).toBeGreaterThan(400);
    expect(iter.height).toBeGreaterThan(160);
    expect(right.position.x + (right.width ?? 200) / 2).toBeLessThanOrEqual(
      (iter.width ?? 0) + 0.5,
    );
    expect(right.position.y + (right.height ?? 100)).toBeLessThanOrEqual(
      (iter.height ?? 0) + 0.5,
    );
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

  it('keeps a lower switch target below an upper target that also links to it', () => {
    const nodes = [
      card('switch', Operator.Switch, 100, 0),
      card('a', Operator.Message, 500, 300),
      card('b', Operator.Message, 500, 0),
    ];
    const edges = [
      edge('switch', 'a', 'upper'),
      edge('switch', 'b', 'lower'),
      edge('a', 'b'),
    ];
    const arranged = arrangeCanvas(nodes, edges, {
      handleY: (_nodeId, handleId) => (handleId === 'upper' ? 10 : 90),
    });
    const a = byId(arranged, 'a');
    const b = byId(arranged, 'b');
    expect(b.position.x).toBeGreaterThan(a.position.x);
    expect(b.position.y).toBeGreaterThanOrEqual(a.position.y);
  });

  it('keeps an inner switch order when the outer handle also reaches those cards', () => {
    const codes = [1, 2, 3, 4].map((index) =>
      card(`code-${index}`, Operator.Code, 1400, index * 40, { height: 80 }),
    );
    const nodes = [
      card('outer', Operator.Switch, 100, 0, { height: 80 }),
      card('inner', Operator.Switch, 500, 0, { height: 80 }),
      card('a', Operator.Message, 900, 400, { height: 80 }),
      card('b', Operator.Message, 900, 40, { height: 80 }),
      card('c', Operator.Message, 500, 160, { height: 80 }),
      ...codes,
    ];
    const edges = [
      edge('outer', 'inner', 'top'),
      edge('outer', 'a', 'top'),
      edge('outer', 'b', 'top'),
      edge('outer', 'c', 'bottom'),
      edge('inner', 'a', 'upper'),
      edge('inner', 'b', 'lower'),
      ...codes.map((node) => edge('inner', node.id, 'upper')),
    ];
    const arranged = arrangeCanvas(nodes, edges, {
      handleY: (_nodeId, handleId) =>
        handleId === 'top' || handleId === 'upper' ? 20 : 120,
    });
    const a = byId(arranged, 'a');
    const b = byId(arranged, 'b');
    const c = byId(arranged, 'c');
    expect(a.position.y).toBeLessThan(b.position.y);
    expect(bottom(b)).toBeLessThanOrEqual(c.position.y);
    expect(c.position.y).toBeGreaterThanOrEqual(
      Math.max(...codes.map((node) => bottom(byId(arranged, node.id)))),
    );
  });

  it('places the next switch output below an agent tool column', () => {
    const nodes = [
      card('switch', Operator.Switch, 100, 0),
      card('agent', Operator.Agent, 500, 0),
      card('tool', Operator.Tool, 80, 900),
      card('lower', Operator.Message, 500, 40),
    ];
    const edges = [
      edge('switch', 'agent', 'upper'),
      edge('switch', 'lower', 'lower'),
      edge('agent', 'tool', NodeHandleId.Tool),
    ];
    const arranged = arrangeCanvas(nodes, edges, {
      handleY: (_nodeId, handleId) => (handleId === 'upper' ? 10 : 90),
    });
    const agent = byId(arranged, 'agent');
    const tool = byId(arranged, 'tool');
    const lower = byId(arranged, 'lower');
    expect(tool.position.x).toBe(agent.position.x);
    expect(tool.position.y).toBeGreaterThanOrEqual(bottom(agent));
    expect(lower.position.y).toBeGreaterThanOrEqual(bottom(tool));
  });

  it('places the next switch output below a sub-agent tool column', () => {
    const nodes = [
      card('switch', Operator.Switch, 100, 0),
      card('agent', Operator.Agent, 500, 0),
      card('sub', Operator.Agent, 900, 700),
      card('tool', Operator.Tool, 40, 1200),
      card('lower', Operator.Message, 500, 40),
    ];
    const edges = [
      edge('switch', 'agent', 'upper'),
      edge('switch', 'lower', 'lower'),
      edge('agent', 'sub', NodeHandleId.AgentBottom),
      edge('sub', 'tool', NodeHandleId.Tool),
    ];
    const arranged = arrangeCanvas(nodes, edges, {
      handleY: (_nodeId, handleId) => (handleId === 'upper' ? 10 : 90),
    });
    const agent = byId(arranged, 'agent');
    const sub = byId(arranged, 'sub');
    const tool = byId(arranged, 'tool');
    const lower = byId(arranged, 'lower');
    expect(sub.position.x).toBe(agent.position.x);
    expect(sub.position.y).toBeGreaterThanOrEqual(bottom(agent));
    expect(tool.position.x).toBe(sub.position.x);
    expect(tool.position.y).toBeGreaterThanOrEqual(bottom(sub));
    expect(lower.position.y).toBeGreaterThanOrEqual(bottom(tool));
  });

  it('keeps a sibling branch clear of a tool on a plain fan-out', () => {
    const nodes = [
      card('begin', Operator.Begin, 0, 0),
      card('agent', Operator.Agent, 400, 0),
      card('tool', Operator.Tool, 40, 800),
      card('other', Operator.Message, 400, 20),
    ];
    const edges = [
      edge('begin', 'agent'),
      edge('begin', 'other'),
      edge('agent', 'tool', NodeHandleId.Tool),
    ];
    const arranged = arrangeCanvas(nodes, edges);
    const agent = byId(arranged, 'agent');
    const tool = byId(arranged, 'tool');
    const other = byId(arranged, 'other');
    expect(tool.position.x).toBe(agent.position.x);
    expect(tool.position.y).toBeGreaterThanOrEqual(bottom(agent));
    const toolBottom = bottom(tool);
    const otherBottom = bottom(other);
    const separated =
      tool.position.y >= otherBottom || other.position.y >= toolBottom;
    const sideBySide =
      Math.abs(tool.position.x - other.position.x) >=
      ((tool.width ?? 200) + (other.width ?? 200)) / 2;
    expect(separated || sideBySide).toBe(true);
  });

  it('moves a tool with its agent when the enclosing frame moves', () => {
    const nodes = [
      card('begin', Operator.Begin, 0, 200),
      card('iter', Operator.Iteration, 800, 0, { width: 700, height: 400 }),
      card('agent', Operator.Agent, 200, 80, { parentId: 'iter' }),
      card('tool', Operator.Tool, 40, 1600),
    ];
    const edges = [
      edge('begin', 'iter'),
      edge('agent', 'tool', NodeHandleId.Tool),
    ];
    const arranged = arrangeCanvas(nodes, edges);
    const iter = byId(arranged, 'iter');
    const agent = byId(arranged, 'agent');
    const tool = byId(arranged, 'tool');
    const parentLeft = iter.position.x - (iter.width ?? 700) / 2;
    const agentAbsX = parentLeft + agent.position.x;
    const agentAbsBottom =
      iter.position.y + agent.position.y + (agent.height ?? 100);
    expect(iter.position.x).not.toBe(800);
    expect(Math.abs(tool.position.x - agentAbsX)).toBeLessThanOrEqual(1);
    expect(tool.position.y).toBeGreaterThanOrEqual(agentAbsBottom - 1);
    expect(tool.position).not.toEqual({ x: 40, y: 1600 });
  });

  it('drops child moves when a fixed frame cannot contain them', () => {
    const nodes = [
      card('iter', Operator.Iteration, 160, 0, { width: 320, height: 360 }),
      card('left', Operator.Message, 160, 40, {
        parentId: 'iter',
        selected: true,
      }),
      card('right', Operator.Message, 160, 200, {
        parentId: 'iter',
        selected: true,
      }),
    ];
    const edges = [edge('left', 'right')];
    const arranged = arrangeCanvas(nodes, edges);
    expect(byId(arranged, 'left').position).toEqual({ x: 160, y: 40 });
    expect(byId(arranged, 'right').position).toEqual({ x: 160, y: 200 });
    expect(byId(arranged, 'iter').width).toBe(320);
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

  it('does not let a nested switch take another handle direct target', () => {
    const nodes = [
      card('outer', Operator.Switch, 100, 0),
      card('inner', Operator.Switch, 400, 0),
      card('kept', Operator.Message, 800, 40),
      card('x', Operator.Message, 800, 200),
      card('y', Operator.Message, 800, 360),
    ];
    const edges = [
      edge('outer', 'inner', 'upper'),
      edge('outer', 'x', 'lower'),
      edge('outer', 'y', 'lower'),
      edge('inner', 'kept', 'out'),
      edge('inner', 'x', 'out'),
    ];
    const arranged = arrangeCanvas(nodes, edges, {
      handleY: (_nodeId, handleId) => (handleId === 'lower' ? 90 : 10),
    });
    const inner = byId(arranged, 'inner');
    const kept = byId(arranged, 'kept');
    const x = byId(arranged, 'x');
    const y = byId(arranged, 'y');
    expect(kept.position.y).toBeLessThan(bottom(inner) + 1);
    expect(x.position.y).toBeGreaterThanOrEqual(bottom(inner));
    expect(y.position.y).toBeGreaterThanOrEqual(bottom(inner));
    expect(bottom(kept)).toBeLessThanOrEqual(x.position.y);
  });

  it('places a filtered direct target in its owning band', () => {
    const nodes = [
      card('outer', Operator.Switch, 100, 0),
      card('inner', Operator.Switch, 400, 0),
      card('kept', Operator.Message, 800, 40),
      card('x', Operator.Message, 800, -1000),
      card('y', Operator.Message, 800, 360),
    ];
    const edges = [
      edge('outer', 'inner', 'upper'),
      edge('outer', 'x', 'lower'),
      edge('outer', 'y', 'lower'),
      edge('inner', 'kept', 'out'),
      edge('inner', 'x', 'out'),
    ];
    const arranged = arrangeCanvas(nodes, edges, {
      handleY: (_nodeId, handleId) => (handleId === 'lower' ? 90 : 10),
    });
    const inner = byId(arranged, 'inner');
    const x = byId(arranged, 'x');
    expect(x.position.y).not.toBe(-1000);
    expect(x.position.y).toBeGreaterThanOrEqual(bottom(inner));
    expect(bottom(byId(arranged, 'kept'))).toBeLessThanOrEqual(x.position.y);
  });

  it('does not land a selected card on another selected card', () => {
    const nodes = [
      card('a', Operator.Message, 100, 300, { selected: true }),
      card('b', Operator.Message, 1000, 0, { selected: true }),
      card('c', Operator.Message, 100, 0),
    ];
    const arranged = arrangeCanvas(nodes, []);
    const a = byId(arranged, 'a');
    const b = byId(arranged, 'b');
    const c = byId(arranged, 'c');
    expect(c.position).toEqual({ x: 100, y: 0 });
    const overlap =
      Math.abs(a.position.x - b.position.x) <
        ((a.width ?? 200) + (b.width ?? 200)) / 2 &&
      a.position.y < b.position.y + (b.height ?? 100) &&
      b.position.y < a.position.y + (a.height ?? 100);
    expect(overlap).toBe(false);
  });

  it('keeps a tool under its agent when that agent shifts off another card', () => {
    const nodes = [
      card('agent', Operator.Agent, 100, 300, { selected: true }),
      card('tool', Operator.Tool, 400, 300, { selected: true }),
      card('block', Operator.Message, 100, 0),
      card('other', Operator.Message, 1000, 0, { selected: true }),
    ];
    const edges = [edge('agent', 'tool', NodeHandleId.Tool)];
    const arranged = arrangeCanvas(nodes, edges);
    const agent = byId(arranged, 'agent');
    const tool = byId(arranged, 'tool');
    expect(byId(arranged, 'block').position).toEqual({ x: 100, y: 0 });
    expect(tool.position.x).toBe(agent.position.x);
    expect(tool.position.y).toBeGreaterThanOrEqual(bottom(agent));
  });

  it('leaves a selected tool under its unselected agent', () => {
    const nodes = [
      card('agent', Operator.Agent, 100, 0),
      card('tool', Operator.Tool, 100, 140, { selected: true }),
      card('message', Operator.Message, 1000, 0, { selected: true }),
    ];
    const edges = [edge('agent', 'tool', NodeHandleId.Tool)];
    const arranged = arrangeCanvas(nodes, edges);
    expect(byId(arranged, 'agent').position).toEqual({ x: 100, y: 0 });
    expect(byId(arranged, 'tool').position.y).toBe(140);
  });

  it('keeps siblings apart after a grown frame pushes the first one down', () => {
    const nodes = [
      card('frame', Operator.Iteration, 250, 0, { width: 500, height: 250 }),
      card('agent', Operator.Agent, 200, 100, { parentId: 'frame' }),
      card('tool', Operator.Tool, 200, 0, { parentId: 'frame' }),
      card('a', Operator.Message, 250, 290),
      card('b', Operator.Message, 250, 430),
    ];
    const edges = [edge('agent', 'tool', NodeHandleId.Tool)];
    const arranged = arrangeCanvas(nodes, edges);
    const a = byId(arranged, 'a');
    const b = byId(arranged, 'b');
    const frame = byId(arranged, 'frame');
    const overlap =
      Math.abs(a.position.x - b.position.x) <
        ((a.width ?? 200) + (b.width ?? 200)) / 2 &&
      a.position.y < b.position.y + (b.height ?? 100) &&
      b.position.y < a.position.y + (a.height ?? 100);
    expect(overlap).toBe(false);
    expect(Math.min(a.position.y, b.position.y)).toBeGreaterThanOrEqual(
      frame.position.y + (frame.height ?? 0),
    );
  });

  it('keeps a shifted card clear of a stationary sibling', () => {
    const nodes = [
      card('frame', Operator.Iteration, 250, 0, {
        width: 500,
        height: 250,
        selected: true,
      }),
      card('agent', Operator.Agent, 200, 100, { parentId: 'frame' }),
      card('tool', Operator.Tool, 200, 0, { parentId: 'frame' }),
      card('a', Operator.Message, 250, 290, { selected: true }),
      card('b', Operator.Message, 250, 430, { selected: true }),
      card('c', Operator.Message, 250, 570),
    ];
    const edges = [edge('agent', 'tool', NodeHandleId.Tool)];
    const arranged = arrangeCanvas(nodes, edges);
    const frame = byId(arranged, 'frame');
    const a = byId(arranged, 'a');
    const b = byId(arranged, 'b');
    const c = byId(arranged, 'c');
    const covers = (left: ArrangeNode, right: ArrangeNode) =>
      Math.abs(left.position.x - right.position.x) <
        ((left.width ?? 200) + (right.width ?? 200)) / 2 &&
      left.position.y < right.position.y + (right.height ?? 100) &&
      right.position.y < left.position.y + (left.height ?? 100);
    expect(c.position).toEqual({ x: 250, y: 570 });
    expect(covers(a, b)).toBe(false);
    expect(covers(a, c)).toBe(false);
    expect(covers(b, c)).toBe(false);
    expect(frame.height).toBeGreaterThan(250);
    expect(a.position.y).toBeGreaterThanOrEqual(
      frame.position.y + (frame.height ?? 0),
    );
    expect(b.position.y).toBeGreaterThanOrEqual(
      frame.position.y + (frame.height ?? 0),
    );
  });

  it('places an earlier handle target when a later switch also reaches it', () => {
    const nodes = [
      card('outer', Operator.Switch, 100, 0),
      card('inner', Operator.Switch, 400, 200),
      card('x', Operator.Message, 800, -1000),
    ];
    const edges = [
      edge('outer', 'x', 'upper'),
      edge('outer', 'inner', 'lower'),
      edge('inner', 'x', 'out'),
    ];
    const arranged = arrangeCanvas(nodes, edges, {
      handleY: (_nodeId, handleId) => (handleId === 'upper' ? 10 : 90),
    });
    const x = byId(arranged, 'x');
    const inner = byId(arranged, 'inner');
    expect(x.position.x).toBeGreaterThan(byId(arranged, 'outer').position.x);
    expect(bottom(x)).toBeLessThanOrEqual(inner.position.y);
  });

  it('grows a frame around a sub-agent tool before the next tool', () => {
    const nodes = [
      card('frame', Operator.Iteration, 250, 0, { width: 500, height: 400 }),
      card('p', Operator.Agent, 200, 0, { parentId: 'frame' }),
      card('s', Operator.Agent, 282, 140, { parentId: 'frame' }),
      card('t', Operator.Tool, 200, 280, { parentId: 'frame' }),
      card('u', Operator.Tool, 118, 140, { parentId: 'frame' }),
    ];
    const edges = [
      edge('p', 's', NodeHandleId.AgentBottom),
      edge('s', 't', NodeHandleId.Tool),
      edge('p', 'u', NodeHandleId.Tool),
    ];
    const arranged = arrangeCanvas(nodes, edges);
    const tool = byId(arranged, 't');
    const next = byId(arranged, 'u');
    const frame = byId(arranged, 'frame');
    expect(next.position.y).toBeGreaterThanOrEqual(bottom(tool));
    expect(frame.height).toBeGreaterThanOrEqual(
      next.position.y + (next.height ?? 100),
    );
  });

  it('keeps an arranged message when the tool will sit under the agent', () => {
    const nodes = [
      card('frame', Operator.Iteration, 250, 0, {
        width: 500,
        height: 500,
        selected: true,
      }),
      card('agent', Operator.Agent, 100, 0, {
        parentId: 'frame',
        selected: true,
      }),
      card('tool', Operator.Tool, 395, 100, {
        parentId: 'frame',
        selected: true,
      }),
      card('message', Operator.Message, 100, 300, {
        parentId: 'frame',
        selected: true,
      }),
      card('sibling', Operator.Message, 610, 0),
    ];
    const edges = [
      edge('agent', 'tool', NodeHandleId.Tool),
      edge('agent', 'message'),
    ];
    const arranged = arrangeCanvas(nodes, edges);
    const frame = byId(arranged, 'frame');
    const message = byId(arranged, 'message');
    const agent = byId(arranged, 'agent');
    expect(byId(arranged, 'sibling').position).toEqual({ x: 610, y: 0 });
    expect(message.position.x).toBeGreaterThan(agent.position.x);
    expect(frame.width).toBeGreaterThan(500);
    expect(
      frame.position.x - frame.width / 2 + frame.width,
    ).toBeLessThanOrEqual(510);
  });

  it('moves a sibling below a frame that grows to fit a tool', () => {
    const nodes = [
      card('frame', Operator.Iteration, 250, 0, { width: 500, height: 250 }),
      card('agent', Operator.Agent, 200, 100, { parentId: 'frame' }),
      card('tool', Operator.Tool, 200, 0, { parentId: 'frame' }),
      card('message', Operator.Message, 900, 400),
    ];
    const edges = [edge('agent', 'tool', NodeHandleId.Tool)];
    const arranged = arrangeCanvas(nodes, edges);
    const frame = byId(arranged, 'frame');
    const message = byId(arranged, 'message');
    const tool = byId(arranged, 'tool');
    const agent = byId(arranged, 'agent');
    expect(frame.height).toBeGreaterThan(250);
    expect(tool.position.y).toBeGreaterThanOrEqual(bottom(agent));
    expect(message.position.y).toBeGreaterThanOrEqual(
      frame.position.y + (frame.height ?? 0),
    );
  });

  it('shifts a selected card below an unselected card it would cover', () => {
    const nodes = [
      card('a', Operator.Message, 100, 0, { selected: true }),
      card('b', Operator.Message, 100, 200, { selected: true }),
      card('c', Operator.Message, 380, 0),
    ];
    const edges = [edge('a', 'b')];
    const arranged = arrangeCanvas(nodes, edges);
    const a = byId(arranged, 'a');
    const b = byId(arranged, 'b');
    const c = byId(arranged, 'c');
    expect(a.position.x).toBeLessThan(b.position.x);
    expect(c.position).toEqual({ x: 380, y: 0 });
    const overlapX =
      Math.abs(b.position.x - c.position.x) <
      ((b.width ?? 200) + (c.width ?? 200)) / 2;
    const overlapY =
      b.position.y < c.position.y + (c.height ?? 100) &&
      c.position.y < b.position.y + (b.height ?? 100);
    expect(overlapX && overlapY).toBe(false);
  });

  it('drops agent and tool moves when the tool would leave a fixed frame', () => {
    const nodes = [
      card('iter', Operator.Iteration, 250, 0, { width: 500, height: 250 }),
      card('agent', Operator.Agent, 200, 100, {
        parentId: 'iter',
        selected: true,
      }),
      card('tool', Operator.Tool, 200, 0, { parentId: 'iter' }),
      card('outside', Operator.Message, 1200, 0, { selected: true }),
    ];
    const edges = [edge('agent', 'tool', NodeHandleId.Tool)];
    const arranged = arrangeCanvas(nodes, edges);
    expect(byId(arranged, 'agent').position).toEqual({ x: 200, y: 100 });
    expect(byId(arranged, 'tool').position).toEqual({ x: 200, y: 0 });
    expect(byId(arranged, 'iter').width).toBe(500);
    expect(byId(arranged, 'iter').height).toBe(250);
  });

  it('grows a selected frame so a tool stays under its agent', () => {
    const nodes = [
      card('iter', Operator.Iteration, 250, 0, {
        width: 500,
        height: 250,
        selected: true,
      }),
      card('agent', Operator.Agent, 200, 40, {
        parentId: 'iter',
        selected: true,
      }),
      card('tool', Operator.Tool, 40, 40, {
        parentId: 'iter',
        selected: true,
      }),
    ];
    const edges = [edge('agent', 'tool', NodeHandleId.Tool)];
    const arranged = arrangeCanvas(nodes, edges);
    const agent = byId(arranged, 'agent');
    const tool = byId(arranged, 'tool');
    const iter = byId(arranged, 'iter');
    expect(tool.position.x).toBe(agent.position.x);
    expect(tool.position.y).toBeGreaterThanOrEqual(bottom(agent));
    expect(tool.position.y + (tool.height ?? 100)).toBeLessThanOrEqual(
      (iter.height ?? 0) + 0.5,
    );
    expect(iter.height).toBeGreaterThan(250);
  });
});
