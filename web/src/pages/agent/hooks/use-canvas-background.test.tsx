import { DefaultCanvasBackground } from '@/components/canvas/canvas-background';
import { CanvasBackgroundMode } from '@/interfaces/database/agent';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook } from '@testing-library/react';
import {
  resetDepartingBackgroundForTests,
  usePersistCanvasBackground,
} from './use-canvas-background';
import useGraphStore from '../store';

const mockSaveGraph = jest.fn();
const mockLoadDepartingCanvasDsl = jest.fn();
let mockRouteId = 'agent-a';
let queryClient = new QueryClient();
const freshDsl = {
  components: {},
  history: [],
  retrieval: [],
  globals: { 'sys.query': 'kept' },
  variables: { topic: { type: 'line', value: 'tax' } },
};

jest.mock('./use-save-graph', () => ({
  useSaveGraph: () => ({ saveGraph: mockSaveGraph }),
}));

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn(), success: jest.fn() },
}));

jest.mock('./canvas-background-detail', () => ({
  loadDepartingCanvasDsl: (...args: unknown[]) =>
    mockLoadDepartingCanvasDsl(...args),
}));

jest.mock('react-router', () => ({
  useParams: () => ({ id: mockRouteId }),
}));

function wrapper({ children }: { children: JSX.Element }) {
  return (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  );
}

describe('usePersistCanvasBackground', () => {
  beforeEach(() => {
    jest.useFakeTimers();
    queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false, gcTime: Infinity } },
    });
    mockSaveGraph.mockReset();
    mockSaveGraph.mockResolvedValue({ code: 0 });
    mockLoadDepartingCanvasDsl.mockReset();
    mockLoadDepartingCanvasDsl.mockResolvedValue(freshDsl);
    resetDepartingBackgroundForTests();
    mockRouteId = 'agent-a';
    useGraphStore.setState({
      nodes: [{ id: 'begin:1' } as never],
      edges: [],
      canvasBackground: DefaultCanvasBackground,
      canvasBackgroundServer: DefaultCanvasBackground,
      canvasLoadEpoch: 2,
      canvasAppliedEpoch: 2,
    });
  });

  afterEach(() => {
    jest.useRealTimers();
    useGraphStore.setState({
      nodes: [],
      edges: [],
      canvasBackground: DefaultCanvasBackground,
      canvasBackgroundServer: DefaultCanvasBackground,
      canvasLoadEpoch: 0,
      canvasAppliedEpoch: 0,
    });
  });

  it('keeps a background pending until the emptied store is loaded', async () => {
    useGraphStore.setState({ canvasLoadEpoch: 3, canvasAppliedEpoch: 2 });
    const { result } = renderHook(() => usePersistCanvasBackground(), {
      wrapper: wrapper as never,
    });

    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#111111' });
    });
    await act(async () => {
      await jest.advanceTimersByTimeAsync(2000);
    });
    expect(mockSaveGraph).not.toHaveBeenCalled();

    useGraphStore.getState().markCanvasApplied();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(1000);
    });
    expect(mockSaveGraph).toHaveBeenCalledWith(
      undefined,
      undefined,
      undefined,
      true,
      undefined,
      expect.objectContaining({
        omitTitle: true,
        backgroundOnly: true,
      }),
    );
  });

  it('saves the departing canvas graph after the route changes', async () => {
    const nodes = [{ id: 'begin:1' } as never];
    useGraphStore.setState({ nodes, edges: [{ id: 'e1' } as never] });
    const { result, rerender } = renderHook(
      () => usePersistCanvasBackground(),
      {
        wrapper: wrapper as never,
      },
    );

    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#f4f4f5' });
    });
    mockRouteId = 'agent-b';
    rerender();
    useGraphStore.setState({
      nodes: [{ id: 'other' } as never],
      edges: [],
      canvasLoadEpoch: 9,
      canvasAppliedEpoch: 0,
    });

    await act(async () => {
      await jest.advanceTimersByTimeAsync(200);
    });

    expect(mockLoadDepartingCanvasDsl).toHaveBeenCalledWith('agent-a');
    expect(mockSaveGraph).toHaveBeenCalledWith(
      undefined,
      undefined,
      undefined,
      true,
      undefined,
      {
        backgroundOnly: true,
        canvasBackground: {
          mode: CanvasBackgroundMode.Color,
          color: '#f4f4f5',
        },
        omitTitle: true,
        expectedDraftEpoch: 0,
      },
    );
    expect(useGraphStore.getState().nodes).toEqual([{ id: 'other' }]);
    expect(useGraphStore.getState().canvasLoadEpoch).toBe(9);
  });

  it('does not flush a background when the departing canvas cannot be read', async () => {
    mockLoadDepartingCanvasDsl.mockResolvedValue(undefined);
    const { result, rerender } = renderHook(
      () => usePersistCanvasBackground(),
      {
        wrapper: wrapper as never,
      },
    );

    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#f4f4f5' });
    });
    mockRouteId = 'agent-b';
    rerender();
    useGraphStore.setState({
      nodes: [{ id: 'other' } as never],
      edges: [],
      canvasLoadEpoch: 9,
      canvasAppliedEpoch: 0,
    });

    await act(async () => {
      await jest.advanceTimersByTimeAsync(200);
    });

    expect(mockLoadDepartingCanvasDsl).toHaveBeenCalledWith('agent-a');
    expect(mockSaveGraph).not.toHaveBeenCalled();

    await act(async () => {
      await jest.advanceTimersByTimeAsync(1000);
    });
    expect(mockSaveGraph).not.toHaveBeenCalled();
    expect(mockLoadDepartingCanvasDsl.mock.calls.length).toBeGreaterThan(1);
    expect(useGraphStore.getState().nodes).toEqual([{ id: 'other' }]);
  });

  it('does not let a departing flush replace a newer edit after returning', async () => {
    let releaseRead: (dsl: typeof freshDsl) => void = () => {};
    mockLoadDepartingCanvasDsl.mockImplementation(
      () =>
        new Promise<typeof freshDsl>((resolve) => {
          releaseRead = resolve;
        }),
    );
    const original = [{ id: 'begin:1' } as never];
    useGraphStore.setState({ nodes: original, edges: [{ id: 'e1' } as never] });
    const { result, rerender } = renderHook(
      () => usePersistCanvasBackground(),
      { wrapper: wrapper as never },
    );

    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#f4f4f5' });
    });
    mockRouteId = 'agent-b';
    rerender();
    useGraphStore.setState({
      nodes: [{ id: 'other' } as never],
      edges: [],
      canvasLoadEpoch: 9,
      canvasAppliedEpoch: 0,
    });
    await act(async () => {
      await jest.advanceTimersByTimeAsync(200);
    });

    const edited = [{ id: 'begin:1' } as never, { id: 'added' } as never];
    mockRouteId = 'agent-a';
    rerender();
    useGraphStore.setState({
      nodes: edited,
      edges: [{ id: 'e1' } as never],
      canvasLoadEpoch: 10,
      canvasAppliedEpoch: 10,
    });
    await act(async () => {
      releaseRead(freshDsl);
      await Promise.resolve();
    });

    expect(mockSaveGraph).not.toHaveBeenCalledWith(
      original,
      undefined,
      undefined,
      true,
      undefined,
      expect.anything(),
    );
    expect(useGraphStore.getState().nodes).toEqual(edited);
    expect(useGraphStore.getState().canvasBackground).toEqual({
      mode: CanvasBackgroundMode.Color,
      color: '#f4f4f5',
    });
  });

  it('saves the captured graph when the editor unmounts', async () => {
    const nodes = [{ id: 'begin:1' } as never];
    useGraphStore.setState({ nodes, edges: [{ id: 'e1' } as never] });
    const { result, unmount } = renderHook(() => usePersistCanvasBackground(), {
      wrapper: wrapper as never,
    });

    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#f4f4f5' });
    });
    unmount();
    useGraphStore.setState({
      nodes: [{ id: 'canvas-c' } as never],
      edges: [],
      canvasBackground: DefaultCanvasBackground,
      canvasLoadEpoch: 4,
      canvasAppliedEpoch: 4,
    });

    await act(async () => {
      await jest.advanceTimersByTimeAsync(200);
    });

    expect(mockSaveGraph).toHaveBeenCalledWith(
      undefined,
      undefined,
      undefined,
      true,
      undefined,
      expect.objectContaining({
        backgroundOnly: true,
        canvasBackground: {
          mode: CanvasBackgroundMode.Color,
          color: '#f4f4f5',
        },
        omitTitle: true,
      }),
    );
    expect(useGraphStore.getState().nodes).toEqual([{ id: 'canvas-c' }]);
    expect(useGraphStore.getState().canvasBackground).toEqual(
      DefaultCanvasBackground,
    );
  });

  it('keeps a newer background chosen after returning', async () => {
    let releaseRead: (dsl: typeof freshDsl) => void = () => {};
    mockLoadDepartingCanvasDsl.mockImplementation(
      () =>
        new Promise<typeof freshDsl>((resolve) => {
          releaseRead = resolve;
        }),
    );
    const { result, rerender } = renderHook(
      () => usePersistCanvasBackground(),
      { wrapper: wrapper as never },
    );

    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#ff0000' });
    });
    mockRouteId = 'agent-b';
    rerender();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(200);
    });

    mockRouteId = 'agent-a';
    rerender();
    useGraphStore.setState({
      nodes: [{ id: 'begin:1' } as never],
      edges: [],
      canvasLoadEpoch: 11,
      canvasAppliedEpoch: 11,
    });
    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#0000ff' });
    });
    await act(async () => {
      releaseRead(freshDsl);
      await Promise.resolve();
    });

    expect(useGraphStore.getState().canvasBackground).toEqual({
      mode: CanvasBackgroundMode.Color,
      color: '#0000ff',
    });
    expect(mockSaveGraph).not.toHaveBeenCalledWith(
      expect.anything(),
      undefined,
      undefined,
      true,
      undefined,
      expect.objectContaining({
        canvasBackground: {
          mode: CanvasBackgroundMode.Color,
          color: '#ff0000',
        },
      }),
    );
  });

  it('saves a remembered background after the canvas is current again', async () => {
    mockLoadDepartingCanvasDsl.mockResolvedValue(undefined);
    const { result, rerender } = renderHook(
      () => usePersistCanvasBackground(),
      { wrapper: wrapper as never },
    );

    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#f4f4f5' });
    });
    mockRouteId = 'agent-b';
    rerender();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(1200);
    });
    expect(mockSaveGraph).not.toHaveBeenCalled();

    mockRouteId = 'agent-a';
    useGraphStore.setState({
      nodes: [{ id: 'begin:1' } as never],
      edges: [],
      canvasLoadEpoch: 12,
      canvasAppliedEpoch: 12,
    });
    rerender();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(400);
    });

    expect(mockSaveGraph).toHaveBeenCalledWith(
      undefined,
      undefined,
      undefined,
      true,
      undefined,
      expect.objectContaining({
        omitTitle: true,
        backgroundOnly: true,
      }),
    );
    expect(useGraphStore.getState().canvasBackground).toEqual({
      mode: CanvasBackgroundMode.Color,
      color: '#f4f4f5',
    });
    expect(useGraphStore.getState().nodes).toEqual([{ id: 'begin:1' }]);
  });

  it('does not drop a pending background because another canvas changed color', async () => {
    let releaseRead: (dsl: typeof freshDsl) => void = () => {};
    mockLoadDepartingCanvasDsl.mockImplementation(
      () =>
        new Promise<typeof freshDsl>((resolve) => {
          releaseRead = resolve;
        }),
    );
    const { result, rerender } = renderHook(
      () => usePersistCanvasBackground(),
      { wrapper: wrapper as never },
    );

    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#ff0000' });
    });
    mockRouteId = 'agent-b';
    rerender();
    useGraphStore.setState({
      nodes: [{ id: 'b' } as never],
      edges: [],
      canvasLoadEpoch: 20,
      canvasAppliedEpoch: 20,
    });
    await act(async () => {
      await jest.advanceTimersByTimeAsync(200);
    });
    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#00ff00' });
    });

    mockRouteId = 'agent-a';
    rerender();
    useGraphStore.setState({
      nodes: [{ id: 'begin:1' } as never],
      edges: [],
      canvasLoadEpoch: 21,
      canvasAppliedEpoch: 21,
    });
    await act(async () => {
      releaseRead(freshDsl);
      await Promise.resolve();
    });

    expect(useGraphStore.getState().canvasBackground).toEqual({
      mode: CanvasBackgroundMode.Color,
      color: '#ff0000',
    });
  });

  it('remembers a color chosen before the graph has loaded', async () => {
    useGraphStore.setState({ canvasLoadEpoch: 6, canvasAppliedEpoch: 5 });
    const { result, rerender } = renderHook(
      () => usePersistCanvasBackground(),
      { wrapper: wrapper as never },
    );

    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#111111' });
    });
    mockRouteId = 'agent-b';
    rerender();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(400);
    });
    expect(mockSaveGraph).not.toHaveBeenCalled();

    mockRouteId = 'agent-a';
    useGraphStore.setState({
      nodes: [{ id: 'begin:1' } as never],
      edges: [],
      canvasLoadEpoch: 7,
      canvasAppliedEpoch: 7,
      canvasBackground: DefaultCanvasBackground,
    });
    rerender();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(400);
    });

    expect(useGraphStore.getState().canvasBackground).toEqual({
      mode: CanvasBackgroundMode.Color,
      color: '#111111',
    });
    expect(mockSaveGraph).toHaveBeenCalledWith(
      undefined,
      undefined,
      undefined,
      true,
      undefined,
      expect.objectContaining({
        omitTitle: true,
        backgroundOnly: true,
      }),
    );
  });

  it('keeps a saved color instead of restoring an older remembered one', async () => {
    mockLoadDepartingCanvasDsl.mockResolvedValue(undefined);
    const { result, rerender } = renderHook(
      () => usePersistCanvasBackground(),
      { wrapper: wrapper as never },
    );

    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#ff0000' });
    });
    mockRouteId = 'agent-b';
    rerender();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(1200);
    });

    mockLoadDepartingCanvasDsl.mockResolvedValue(freshDsl);
    mockRouteId = 'agent-a';
    useGraphStore.setState({
      nodes: [{ id: 'begin:1' } as never],
      edges: [{ id: 'e1' } as never],
      canvasLoadEpoch: 30,
      canvasAppliedEpoch: 30,
    });
    rerender();
    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#0000ff' });
    });
    mockRouteId = 'agent-b';
    rerender();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(400);
    });

    mockRouteId = 'agent-a';
    useGraphStore.setState({
      nodes: [{ id: 'begin:1' } as never],
      edges: [],
      canvasLoadEpoch: 31,
      canvasAppliedEpoch: 31,
      canvasBackground: {
        mode: CanvasBackgroundMode.Color,
        color: '#0000ff',
      },
    });
    rerender();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(400);
    });

    expect(useGraphStore.getState().canvasBackground).toEqual({
      mode: CanvasBackgroundMode.Color,
      color: '#0000ff',
    });
  });

  it('remembers the color when the departure save fails', async () => {
    mockSaveGraph.mockResolvedValue({ code: 1 });
    const nodes = [{ id: 'begin:1' } as never];
    useGraphStore.setState({ nodes, edges: [{ id: 'e1' } as never] });
    const { result, unmount } = renderHook(() => usePersistCanvasBackground(), {
      wrapper: wrapper as never,
    });

    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#f4f4f5' });
    });
    unmount();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(200);
    });

    mockSaveGraph.mockResolvedValue({ code: 0 });
    mockRouteId = 'agent-a';
    useGraphStore.setState({
      nodes,
      edges: [],
      canvasLoadEpoch: 40,
      canvasAppliedEpoch: 40,
      canvasBackground: DefaultCanvasBackground,
    });
    renderHook(() => usePersistCanvasBackground(), {
      wrapper: wrapper as never,
    });
    await act(async () => {
      await jest.advanceTimersByTimeAsync(400);
    });

    expect(useGraphStore.getState().canvasBackground).toEqual({
      mode: CanvasBackgroundMode.Color,
      color: '#f4f4f5',
    });
  });

  it('does not let an older departure save erase a newer color', async () => {
    let releaseSave: (result: { code: number }) => void = () => {};
    mockSaveGraph.mockImplementation(
      () =>
        new Promise<{ code: number }>((resolve) => {
          releaseSave = resolve;
        }),
    );
    const nodes = [{ id: 'begin:1' } as never];
    useGraphStore.setState({ nodes, edges: [{ id: 'e1' } as never] });
    const { result, rerender } = renderHook(
      () => usePersistCanvasBackground(),
      { wrapper: wrapper as never },
    );

    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#ff0000' });
    });
    mockRouteId = 'agent-b';
    rerender();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(200);
    });

    mockRouteId = 'agent-a';
    useGraphStore.setState({
      nodes: [],
      edges: [],
      canvasLoadEpoch: 50,
      canvasAppliedEpoch: 49,
    });
    rerender();
    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#0000ff' });
    });
    mockRouteId = 'agent-b';
    rerender();

    await act(async () => {
      releaseSave({ code: 0 });
      await Promise.resolve();
    });

    mockRouteId = 'agent-a';
    useGraphStore.setState({
      nodes,
      edges: [],
      canvasLoadEpoch: 51,
      canvasAppliedEpoch: 51,
      canvasBackground: DefaultCanvasBackground,
    });
    rerender();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(400);
    });

    expect(useGraphStore.getState().canvasBackground).toEqual({
      mode: CanvasBackgroundMode.Color,
      color: '#0000ff',
    });
  });

  it('restores the latest departure color while that save is still pending', async () => {
    mockLoadDepartingCanvasDsl.mockResolvedValue(undefined);
    const { result, rerender } = renderHook(
      () => usePersistCanvasBackground(),
      { wrapper: wrapper as never },
    );

    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#ff0000' });
    });
    mockRouteId = 'agent-b';
    rerender();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(1200);
    });
    expect(mockSaveGraph).not.toHaveBeenCalled();

    mockLoadDepartingCanvasDsl.mockImplementation(() => new Promise(() => {}));
    mockRouteId = 'agent-a';
    useGraphStore.setState({
      nodes: [{ id: 'begin:1' } as never],
      edges: [{ id: 'e1' } as never],
      canvasLoadEpoch: 60,
      canvasAppliedEpoch: 60,
      canvasBackground: DefaultCanvasBackground,
    });
    rerender();
    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#0000ff' });
    });
    mockRouteId = 'agent-b';
    rerender();
    useGraphStore.setState({
      nodes: [{ id: 'other' } as never],
      edges: [],
      canvasLoadEpoch: 61,
      canvasAppliedEpoch: 0,
      canvasBackground: DefaultCanvasBackground,
    });

    mockRouteId = 'agent-a';
    useGraphStore.setState({
      nodes: [{ id: 'begin:1' } as never],
      edges: [],
      canvasLoadEpoch: 62,
      canvasAppliedEpoch: 62,
      canvasBackground: DefaultCanvasBackground,
    });
    rerender();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(400);
    });

    expect(useGraphStore.getState().canvasBackground).toEqual({
      mode: CanvasBackgroundMode.Color,
      color: '#0000ff',
    });
  });

  it('keeps a color whose save is still in flight when the canvas is reopened', async () => {
    let releaseSave: (result: { code: number }) => void = () => {};
    mockSaveGraph.mockImplementation(
      () =>
        new Promise<{ code: number }>((resolve) => {
          releaseSave = resolve;
        }),
    );
    const { result, rerender } = renderHook(
      () => usePersistCanvasBackground(),
      { wrapper: wrapper as never },
    );

    act(() => {
      result.current({ mode: CanvasBackgroundMode.Color, color: '#ff0000' });
    });
    await act(async () => {
      await jest.advanceTimersByTimeAsync(1000);
    });
    expect(mockSaveGraph).toHaveBeenCalled();

    mockRouteId = 'agent-b';
    rerender();
    useGraphStore.setState({
      nodes: [{ id: 'other' } as never],
      edges: [],
      canvasLoadEpoch: 8,
      canvasAppliedEpoch: 0,
      canvasBackground: DefaultCanvasBackground,
    });
    mockRouteId = 'agent-a';
    useGraphStore.setState({
      nodes: [{ id: 'begin:1' } as never],
      edges: [],
      canvasLoadEpoch: 9,
      canvasAppliedEpoch: 9,
      canvasBackground: DefaultCanvasBackground,
      canvasBackgroundServer: DefaultCanvasBackground,
      canvasBackgroundEdit: 0,
      canvasBackgroundAck: 0,
    });
    rerender();
    await act(async () => {
      await jest.advanceTimersByTimeAsync(50);
    });

    expect(useGraphStore.getState().canvasBackground).toEqual({
      mode: CanvasBackgroundMode.Color,
      color: '#ff0000',
    });

    await act(async () => {
      releaseSave({ code: 0 });
      await Promise.resolve();
    });
    expect(useGraphStore.getState().canvasBackground).toEqual({
      mode: CanvasBackgroundMode.Color,
      color: '#ff0000',
    });
  });
});
