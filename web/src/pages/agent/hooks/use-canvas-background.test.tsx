import { act, renderHook, waitFor } from '@testing-library/react';
import {
  consumeCanvasDraftRestored,
  noteCanvasDraftRestored,
  useDraftCanvasBackground,
} from '@/components/canvas/canvas-background';
import useGraphStore from '../store';
import { useCanvasBackground } from './use-canvas-background';
import { useFetchDataOnMount } from './use-fetch-data';
import { enqueueDraftSave, useSaveGraph } from './use-save-graph';

const mockSaveAgent = jest.fn();
const mockUseFetchAgent = jest.fn();

jest.mock('@/hooks/use-llm-request', () => ({
  useModelValidIds: () => ({ resolveValidIds: jest.fn() }),
}));
jest.mock('@/components/model-tree-select', () => ({
  ModelTypeMap: { llm_id: ['chat'] },
}));
jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn(), success: jest.fn() },
}));
jest.mock('@/locales/config', () => ({
  __esModule: true,
  default: { t: (key: string) => key },
}));
jest.mock('@/ee/hooks/use-agent-presence', () => ({
  useFetchCanvasPresence: () => ({ data: { operator_permission: 0 } }),
}));
jest.mock('@/ee/pages/agent/can-edit-agent', () => ({
  useCanEditAgent: () => true,
}));
jest.mock('react-router', () => ({ useParams: () => ({ id: 'agent-1' }) }));
jest.mock('@/hooks/use-agent-request', () => ({
  useFetchAgent: () => mockUseFetchAgent(),
  useSaveAgent: () => ({ saveAgent: mockSaveAgent, loading: false }),
}));

const note = (x: number) => ({
  id: 'note-1',
  position: { x, y: 0 },
  data: { label: 'Note', name: 'Note', form: {} },
});

const agent = (
  x: number,
  background?: Record<string, unknown>,
  legacy = false,
) => ({
  id: 'agent-1',
  title: 'Draft',
  dsl: {
    components: {},
    history: [],
    retrieval: [],
    variables: {},
    graph: { nodes: [note(x)], edges: [] },
    globals: legacy
      ? {
          'sys.query': 'keep',
          'sys.canvas_background': { mode: 'color', color: '#111827' },
        }
      : { 'sys.query': 'keep' },
    ...(background ? { canvas_background: background } : {}),
  },
});

describe('canvas background draft', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    sessionStorage.clear();
    mockSaveAgent.mockResolvedValue({ code: 0, data: {} });
    useGraphStore.setState({ nodes: [], edges: [], editedNodeFormIds: [] });
    consumeCanvasDraftRestored('agent-1');
    useDraftCanvasBackground.setState({ settings: {}, held: {} });
    mockUseFetchAgent.mockReturnValue({
      data: agent(0, undefined, true),
      loading: false,
      refetch: jest.fn(),
    });
  });

  it('saves the live graph with the new background and keeps a restored background', async () => {
    const { result, rerender } = renderHook(() => {
      useFetchDataOnMount();
      return {
        background: useCanvasBackground(),
        saveGraph: useSaveGraph(false, true).saveGraph,
      };
    });

    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position).toEqual({
        x: 0,
        y: 0,
      });
    });

    act(() => {
      useGraphStore.getState().setNodes([note(40)]);
    });

    await act(async () => {
      await result.current.background.update({
        mode: 'color',
        color: '#112233',
      });
    });

    expect(useGraphStore.getState().nodes[0].position).toEqual({ x: 40, y: 0 });
    const saved = mockSaveAgent.mock.calls[0][0];
    expect(saved.autosave).toBe(true);
    expect(saved.dsl.canvas_background).toEqual({
      mode: 'color',
      color: '#112233',
    });
    expect(saved.dsl.globals['sys.canvas_background']).toBeUndefined();
    expect(saved.dsl.globals['sys.query']).toBe('keep');
    expect(saved.dsl.graph.nodes[0].position).toEqual({ x: 40, y: 0 });

    noteCanvasDraftRestored('agent-1');
    mockUseFetchAgent.mockReturnValue({
      data: agent(5),
      loading: false,
      refetch: jest.fn(),
    });
    rerender();

    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position).toEqual({
        x: 5,
        y: 0,
      });
    });

    await act(async () => {
      await result.current.saveGraph(undefined, undefined, undefined, true);
    });

    const restored = mockSaveAgent.mock.calls.at(-1)[0];
    expect(restored.autosave).toBe(true);
    expect(restored.dsl.canvas_background).toEqual({ mode: 'default' });
    expect(restored.dsl.graph.nodes[0].position).toEqual({ x: 5, y: 0 });
    expect(restored.dsl.globals['sys.canvas_background']).toBeUndefined();
  });

  it('keeps a queued write bound to the canvas that started it', async () => {
    let releaseFirst: (value: { code: number; data: object }) => void = () =>
      undefined;
    mockSaveAgent.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          releaseFirst = resolve;
        }),
    );
    const { result } = renderHook(() => {
      useFetchDataOnMount();
      return {
        background: useCanvasBackground(),
        saveGraph: useSaveGraph(false, true).saveGraph,
      };
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });

    act(() => {
      useGraphStore.getState().setNodes([note(40)]);
    });
    let first: Promise<unknown> | undefined;
    act(() => {
      first = result.current.saveGraph(undefined, undefined, undefined, true);
    });
    await waitFor(() => expect(mockSaveAgent).toHaveBeenCalledTimes(1));

    mockSaveAgent.mockResolvedValueOnce({ code: 0, data: {} });
    let second: Promise<unknown> | undefined;
    act(() => {
      second = result.current.background.update({
        mode: 'color',
        color: '#112233',
      });
    });
    act(() => {
      useGraphStore.getState().setNodes([note(9)]);
    });

    await act(async () => {
      releaseFirst({ code: 0, data: {} });
      await first;
      await second;
    });

    const queued = mockSaveAgent.mock.calls[1][0];
    expect(queued.id).toBe('agent-1');
    expect(queued.dsl.graph.nodes[0].position).toEqual({ x: 40, y: 0 });
    expect(queued.dsl.canvas_background).toEqual({
      mode: 'color',
      color: '#112233',
    });
  });

  it('keeps a newer background when a detail refresh returns the previous one', async () => {
    let release: (value: { code: number; data: object }) => void = () =>
      undefined;
    mockSaveAgent.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          release = resolve;
        }),
    );
    const { result, rerender } = renderHook(() => {
      useFetchDataOnMount();
      return {
        background: useCanvasBackground(),
        saveGraph: useSaveGraph(false, true).saveGraph,
      };
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });

    let pending: Promise<unknown> | undefined;
    act(() => {
      pending = result.current.background.update({
        mode: 'color',
        color: '#112233',
      });
    });
    await waitFor(() => expect(mockSaveAgent).toHaveBeenCalledTimes(1));

    mockUseFetchAgent.mockReturnValue({
      data: agent(0, { mode: 'color', color: '#111827' }),
      loading: false,
      refetch: jest.fn(),
    });
    rerender();
    expect(useDraftCanvasBackground.getState().settings['agent-1']).toEqual({
      mode: 'color',
      color: '#112233',
    });

    mockSaveAgent.mockResolvedValue({ code: 0, data: {} });
    await act(async () => {
      release({ code: 0, data: {} });
      await pending;
      await result.current.saveGraph(undefined, undefined, undefined, true);
    });
    expect(mockSaveAgent.mock.calls.at(-1)[0].dsl.canvas_background).toEqual({
      mode: 'color',
      color: '#112233',
    });
  });

  it('restores a version only after the pending draft write', async () => {
    let release: (value: { code: number; data: object }) => void = () =>
      undefined;
    mockSaveAgent.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          release = resolve;
        }),
    );
    const { result, rerender } = renderHook(() => {
      useFetchDataOnMount();
      return {
        background: useCanvasBackground(),
        saveGraph: useSaveGraph(false, true).saveGraph,
      };
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });

    let pending: Promise<unknown> | undefined;
    act(() => {
      pending = result.current.background.update({
        mode: 'color',
        color: '#112233',
      });
    });
    await waitFor(() => expect(mockSaveAgent).toHaveBeenCalledTimes(1));

    let restored = false;
    const restore = enqueueDraftSave(async () => {
      restored = true;
      noteCanvasDraftRestored('agent-1');
      return true;
    });
    expect(restored).toBe(false);

    mockSaveAgent.mockResolvedValue({ code: 0, data: {} });
    await act(async () => {
      release({ code: 0, data: {} });
      await pending;
      await restore;
    });
    expect(restored).toBe(true);

    mockUseFetchAgent.mockReturnValue({
      data: agent(5),
      loading: false,
      refetch: jest.fn(),
    });
    rerender();
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(5);
    });
    expect(useDraftCanvasBackground.getState().settings['agent-1']).toEqual({
      mode: 'default',
    });

    await act(async () => {
      await result.current.saveGraph(undefined, undefined, undefined, true);
    });
    const saved = mockSaveAgent.mock.calls.at(-1)[0];
    expect(saved.dsl.canvas_background).toEqual({ mode: 'default' });
    expect(saved.dsl.graph.nodes[0].position).toEqual({ x: 5, y: 0 });
  });
});
