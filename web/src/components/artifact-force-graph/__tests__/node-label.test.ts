import { renderNodeLabel } from '../node-label';
import { MinNodeRadius, NodeRelSize } from '../node-style';

const RootTokens: Record<string, string> = {
  '--text-primary': '22 22 24',
  '--bg-canvas': '246 246 247',
};

function createContext() {
  const calls: Array<[string, number, number]> = [];
  const ctx = {
    font: '',
    textAlign: '',
    textBaseline: '',
    fillStyle: '',
    strokeStyle: '',
    lineWidth: 0,
    lineJoin: '',
    fillText: (...args: [string, number, number]) => calls.push(args),
    strokeText: (...args: [string, number, number]) => calls.push(args),
  };
  return { ctx: ctx as unknown as CanvasRenderingContext2D, calls };
}

beforeEach(() => {
  jest.spyOn(window, 'getComputedStyle').mockReturnValue({
    getPropertyValue: (name: string) => RootTokens[name] ?? '',
  } as CSSStyleDeclaration);
});

it.each([MinNodeRadius, 9, 14])(
  'draws the label below the circle for a node of size %s',
  (radius) => {
    const { ctx, calls } = createContext();
    renderNodeLabel(
      { x: 100, y: 50, name: 'Gear', __radius: radius } as never,
      ctx,
      1,
    );

    const circleBottom = 50 + Math.sqrt(radius) * NodeRelSize;
    expect(calls).toEqual([
      ['Gear', 100, circleBottom + 1],
      ['Gear', 100, circleBottom + 1],
    ]);
    expect(calls[0][2]).toBeGreaterThan(circleBottom);
  },
);

it('uses the primary text token over a canvas-colored outline', () => {
  const { ctx } = createContext();
  renderNodeLabel({ x: 0, y: 0, name: 'Gear' } as never, ctx, 1);

  expect(ctx.fillStyle).toBe('rgb(22 22 24)');
  expect(ctx.strokeStyle).toBe('rgb(246 246 247)');
});
