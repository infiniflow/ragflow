import { DefaultCanvasBackground } from '@/components/canvas/canvas-background';
import { CanvasBackgroundMode } from '@/interfaces/database/agent';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook } from '@testing-library/react';
import { usePersistCanvasBackground } from './use-canvas-background';
import useGraphStore from '../store';

const mockSaveGraph = jest.fn();
let mockRouteId = 'agent-a';
let queryClient = new QueryClient();

jest.mock('./use-save-graph', () => ({
  useSaveGraph: () => ({ saveGraph: mockSaveGraph }),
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

    expect(mockSaveGraph).toHaveBeenCalledWith(
      nodes,
      undefined,
      undefined,
      true,
      undefined,
      {
        edges: [{ id: 'e1' }],
        canvasBackground: {
          mode: CanvasBackgroundMode.Color,
          color: '#f4f4f5',
        },
      },
    );
  });
});
