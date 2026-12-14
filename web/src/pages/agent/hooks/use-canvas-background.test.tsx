import { act, renderHook, waitFor } from '@testing-library/react';
import {
  consumeCanvasDraftRestored,
  noteCanvasDraftRestored,
  useDraftCanvasBackground,
} from '@/components/canvas/canvas-background';
import useGraphStore from '../store';
import { useCanvasBackground } from './use-canvas-background';
import { useFetchDataOnMount } from './use-fetch-data';
import {
  imageSelectionStillOnCanvas,
  noteWidgetSettings,
  resetDraftSessionForTests,
  setActiveAgentId,
  setGraphOwner,
} from './draft-session';
import { enqueueDraftSave, useSaveGraph } from './use-save-graph';
import { queueCanvasRestore } from './restore-canvas-draft';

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
    resetDraftSessionForTests();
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

  it('does not write a background onto a canvas after the editor has switched', async () => {
    const { result } = renderHook(() => {
      useFetchDataOnMount();
      return { background: useCanvasBackground() };
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });

    act(() => {
      setActiveAgentId('agent-2');
      setGraphOwner('agent-2');
      useGraphStore.getState().setNodes([note(9)]);
    });

    await act(async () => {
      await result.current.background.update({
        mode: 'color',
        color: '#112233',
      });
    });

    expect(mockSaveAgent).not.toHaveBeenCalled();
    expect(useDraftCanvasBackground.getState().settings['agent-1']).toEqual({
      mode: 'color',
      color: '#111827',
    });
  });

  it('keeps a pending graph edit when an older detail response arrives', async () => {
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
      return { saveGraph: useSaveGraph(false, true).saveGraph };
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });

    act(() => {
      useGraphStore.getState().setNodes([note(40)]);
    });
    let pending: Promise<unknown> | undefined;
    act(() => {
      pending = result.current.saveGraph(undefined, undefined, undefined, true);
    });
    await waitFor(() => expect(mockSaveAgent).toHaveBeenCalledTimes(1));

    mockUseFetchAgent.mockReturnValue({
      data: agent(1),
      loading: false,
      refetch: jest.fn(),
    });
    rerender();
    expect(useGraphStore.getState().nodes[0]?.position).toEqual({
      x: 40,
      y: 0,
    });

    mockSaveAgent.mockResolvedValue({ code: 0, data: {} });
    await act(async () => {
      release({ code: 0, data: {} });
      await pending;
      await result.current.saveGraph(undefined, undefined, undefined, true);
    });
    expect(
      mockSaveAgent.mock.calls.at(-1)[0].dsl.graph.nodes[0].position,
    ).toEqual({ x: 40, y: 0 });
  });

  it('rebuilds a background chosen during restore onto the restored graph', async () => {
    const { result } = renderHook(() => {
      useFetchDataOnMount();
      return { background: useCanvasBackground() };
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });
    act(() => {
      useGraphStore.getState().setNodes([note(40)]);
    });

    const restore = queueCanvasRestore(
      'agent-1',
      agent(5).dsl,
      async () => true,
    );
    let color: Promise<unknown> = Promise.resolve();
    act(() => {
      color = result.current.background.update({
        mode: 'color',
        color: '#112233',
      });
    });
    await act(async () => {
      await restore;
      await color;
    });

    expect(mockSaveAgent).toHaveBeenCalledTimes(1);
    const saved = mockSaveAgent.mock.calls[0][0];
    expect(saved.dsl.graph.nodes[0].position).toEqual({ x: 5, y: 0 });
    expect(saved.dsl.canvas_background).toEqual({
      mode: 'color',
      color: '#112233',
    });
    expect(useDraftCanvasBackground.getState().settings['agent-1']).toEqual({
      mode: 'color',
      color: '#112233',
    });
  });

  it('keeps the later choice when an earlier save of the same color fails', async () => {
    let rejectFirst: (error: Error) => void = () => undefined;
    mockSaveAgent.mockImplementationOnce(
      () =>
        new Promise((_resolve, reject) => {
          rejectFirst = reject;
        }),
    );
    const { result } = renderHook(() => {
      useFetchDataOnMount();
      return { background: useCanvasBackground() };
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });

    let first: Promise<unknown> = Promise.resolve();
    act(() => {
      first = result.current.background.update({
        mode: 'color',
        color: '#112233',
      });
    });
    await waitFor(() => expect(mockSaveAgent).toHaveBeenCalledTimes(1));
    mockSaveAgent.mockResolvedValueOnce({ code: 0, data: {} });
    let second: Promise<unknown> = Promise.resolve();
    act(() => {
      second = result.current.background.update({
        mode: 'color',
        color: '#112233',
      });
    });

    await act(async () => {
      rejectFirst(new Error('failed'));
      await first;
      await second;
    });

    expect(useDraftCanvasBackground.getState().settings['agent-1']).toEqual({
      mode: 'color',
      color: '#112233',
    });
    expect(mockSaveAgent.mock.calls.at(-1)[0].dsl.canvas_background).toEqual({
      mode: 'color',
      color: '#112233',
    });
  });

  it('treats an image selection as stale once another canvas is active', () => {
    setActiveAgentId('agent-1');
    expect(imageSelectionStillOnCanvas('agent-1')).toBe(true);
    setActiveAgentId('agent-2');
    expect(imageSelectionStillOnCanvas('agent-1')).toBe(false);
  });

  it('does not save an empty graph while detail for that canvas is still unsettled', async () => {
    const { result } = renderHook(() => {
      useFetchDataOnMount();
      return { background: useCanvasBackground() };
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });
    act(() => {
      setGraphOwner(null);
      useGraphStore.getState().setNodes([]);
      useGraphStore.getState().setEdges([]);
    });
    await act(async () => {
      await result.current.background.update({
        mode: 'color',
        color: '#112233',
      });
    });
    expect(mockSaveAgent).not.toHaveBeenCalled();
  });

  it('reapplies a skipped detail response when the draft queue drains', async () => {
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
      return { saveGraph: useSaveGraph(false, true).saveGraph };
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });
    let pending: Promise<unknown> | undefined;
    act(() => {
      pending = result.current.saveGraph(undefined, undefined, undefined, true);
    });
    await waitFor(() => expect(mockSaveAgent).toHaveBeenCalledTimes(1));
    act(() => {
      setGraphOwner(null);
      useGraphStore.getState().setNodes([]);
      useGraphStore.getState().setEdges([]);
    });
    mockUseFetchAgent.mockReturnValue({
      data: agent(7),
      loading: false,
      refetch: jest.fn(),
    });
    rerender();
    expect(useGraphStore.getState().nodes).toEqual([]);
    mockSaveAgent.mockResolvedValue({ code: 0, data: {} });
    await act(async () => {
      release({ code: 0, data: {} });
      await pending;
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });
  });

  it('rebuilds a background chosen during a second restore onto that restore', async () => {
    const { result } = renderHook(() => {
      useFetchDataOnMount();
      return { background: useCanvasBackground() };
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });
    let releaseSecond: (value: boolean) => void = () => undefined;
    const first = queueCanvasRestore('agent-1', agent(5).dsl, async () => true);
    const second = queueCanvasRestore(
      'agent-1',
      agent(8).dsl,
      () =>
        new Promise((resolve) => {
          releaseSecond = resolve;
        }),
    );
    await waitFor(() =>
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(5),
    );
    let color: Promise<unknown> = Promise.resolve();
    act(() => {
      color = result.current.background.update({
        mode: 'color',
        color: '#112233',
      });
    });
    await act(async () => {
      releaseSecond(true);
      await first;
      await second;
      await color;
    });
    const saved = mockSaveAgent.mock.calls.at(-1)[0];
    expect(saved.dsl.graph.nodes[0].position).toEqual({ x: 8, y: 0 });
    expect(saved.dsl.canvas_background).toEqual({
      mode: 'color',
      color: '#112233',
    });
  });

  it('keeps the restored background when stale detail is still cached', async () => {
    const colored = agent(0, { mode: 'color', color: '#112233' });
    mockUseFetchAgent.mockReturnValue({
      data: colored,
      loading: false,
      refetch: jest.fn(),
    });
    const { result, rerender } = renderHook(() => {
      useFetchDataOnMount();
      return {
        background: useCanvasBackground(),
        saveGraph: useSaveGraph(false, true).saveGraph,
      };
    });
    await waitFor(() => {
      expect(useDraftCanvasBackground.getState().settings['agent-1']).toEqual({
        mode: 'color',
        color: '#112233',
      });
    });
    await act(async () => {
      await queueCanvasRestore('agent-1', agent(5).dsl, async () => true);
    });
    rerender();
    expect(useDraftCanvasBackground.getState().settings['agent-1']).toEqual({
      mode: 'default',
    });
    await act(async () => {
      await result.current.saveGraph(undefined, undefined, undefined, true);
    });
    const saved = mockSaveAgent.mock.calls.at(-1)[0];
    expect(saved.dsl.canvas_background).toEqual({ mode: 'default' });
    expect(saved.dsl.graph.nodes[0].position.x).toBe(5);
  });

  it('applies a variable edit onto the restored graph', async () => {
    const { result } = renderHook(() => {
      useFetchDataOnMount();
      return { saveGraph: useSaveGraph(false, true).saveGraph };
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });
    const restore = queueCanvasRestore(
      'agent-1',
      agent(5).dsl,
      async () => true,
    );
    let saved: Promise<unknown> = Promise.resolve();
    act(() => {
      saved = result.current.saveGraph(undefined, {
        globalVariables: {
          topic: { type: 'line', value: 'keep' },
        },
      });
    });
    await act(async () => {
      await restore;
      await saved;
    });
    const dsl = mockSaveAgent.mock.calls.at(-1)[0].dsl;
    expect(dsl.graph.nodes[0].position.x).toBe(5);
    expect(dsl.variables.topic.value).toBe('keep');
  });

  it('rolls a rejected choice back to the last confirmed background', async () => {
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
      return { background: useCanvasBackground() };
    });
    await waitFor(() => {
      expect(useDraftCanvasBackground.getState().settings['agent-1']).toEqual({
        mode: 'color',
        color: '#111827',
      });
    });
    let first: Promise<unknown> = Promise.resolve();
    act(() => {
      first = result.current.background.update({
        mode: 'color',
        color: '#0000ff',
      });
    });
    await waitFor(() => expect(mockSaveAgent).toHaveBeenCalledTimes(1));
    mockSaveAgent.mockResolvedValueOnce({ code: 102, data: {} });
    let second: Promise<unknown> = Promise.resolve();
    act(() => {
      second = result.current.background.update({
        mode: 'color',
        color: '#ff0000',
      });
    });
    await act(async () => {
      releaseFirst({ code: 102, data: {} });
      await first;
      await second;
    });
    expect(useDraftCanvasBackground.getState().settings['agent-1']).toEqual({
      mode: 'color',
      color: '#111827',
    });
  });

  it('rolls a failed choice back to a background that succeeded after it was picked', async () => {
    let releaseBlue: (value: { code: number; data: object }) => void = () =>
      undefined;
    mockSaveAgent.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          releaseBlue = resolve;
        }),
    );
    const { result } = renderHook(() => {
      useFetchDataOnMount();
      return { background: useCanvasBackground() };
    });
    await waitFor(() => {
      expect(useDraftCanvasBackground.getState().settings['agent-1']).toEqual({
        mode: 'color',
        color: '#111827',
      });
    });
    let blue: Promise<unknown> = Promise.resolve();
    act(() => {
      blue = result.current.background.update({
        mode: 'color',
        color: '#0000ff',
      });
    });
    await waitFor(() => expect(mockSaveAgent).toHaveBeenCalledTimes(1));
    mockSaveAgent.mockResolvedValueOnce({ code: 102, data: {} });
    let red: Promise<unknown> = Promise.resolve();
    act(() => {
      red = result.current.background.update({
        mode: 'color',
        color: '#ff0000',
      });
    });
    await act(async () => {
      releaseBlue({ code: 0, data: { update_time: 20 } });
      await blue;
      await red;
    });
    expect(useDraftCanvasBackground.getState().settings['agent-1']).toEqual({
      mode: 'color',
      color: '#0000ff',
    });
  });

  it('sends each background chosen during a restore, not the last one twice', async () => {
    const { result } = renderHook(() => {
      useFetchDataOnMount();
      return { background: useCanvasBackground() };
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });
    let releaseRestore: (value: boolean) => void = () => undefined;
    const restore = queueCanvasRestore(
      'agent-1',
      agent(5).dsl,
      () =>
        new Promise((resolve) => {
          releaseRestore = resolve;
        }),
    );
    let blue: Promise<unknown> = Promise.resolve();
    let red: Promise<unknown> = Promise.resolve();
    act(() => {
      blue = result.current.background.update({
        mode: 'color',
        color: '#0000ff',
      });
      red = result.current.background.update({
        mode: 'color',
        color: '#ff0000',
      });
    });
    await act(async () => {
      await Promise.resolve();
      releaseRestore(true);
      await restore;
      await blue;
      await red;
    });
    const colors = mockSaveAgent.mock.calls.map(
      (call) => call[0].dsl.canvas_background.color,
    );
    expect(colors).toEqual(['#0000ff', '#ff0000']);
  });

  it('keeps restored variables that the edit did not change', async () => {
    mockUseFetchAgent.mockReturnValue({
      data: {
        ...agent(0, undefined, true),
        dsl: {
          ...agent(0, undefined, true).dsl,
          variables: { topic: { type: 'line', value: 'old' } },
        },
      },
      loading: false,
      refetch: jest.fn(),
    });
    const restored = agent(5);
    restored.dsl.variables = {
      region: { type: 'line', value: 'ist' },
      topic: { type: 'line', value: 'draft' },
    };
    const { result } = renderHook(() => {
      useFetchDataOnMount();
      return { saveGraph: useSaveGraph(false, true).saveGraph };
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });
    const restore = queueCanvasRestore(
      'agent-1',
      restored.dsl,
      async () => true,
    );
    let saved: Promise<unknown> = Promise.resolve();
    act(() => {
      saved = result.current.saveGraph(undefined, {
        globalVariables: {
          topic: { type: 'line', value: 'old' },
          language: { type: 'line', value: 'tr' },
        },
      });
    });
    await act(async () => {
      await restore;
      await saved;
    });
    const variables = mockSaveAgent.mock.calls.at(-1)[0].dsl.variables;
    expect(variables.region.value).toBe('ist');
    expect(variables.topic.value).toBe('draft');
    expect(variables.language.value).toBe('tr');
  });

  it('does not let a late restore replace a newer background', async () => {
    const { result, rerender } = renderHook(() => {
      useFetchDataOnMount();
      return { background: useCanvasBackground() };
    });
    await waitFor(() => {
      expect(useDraftCanvasBackground.getState().settings['agent-1']).toEqual({
        mode: 'color',
        color: '#111827',
      });
    });
    noteCanvasDraftRestored('agent-1');
    await act(async () => {
      await result.current.background.update({
        mode: 'color',
        color: '#0000ff',
      });
    });
    mockUseFetchAgent.mockReturnValue({
      data: agent(3, { mode: 'color', color: '#111827' }),
      loading: false,
      refetch: jest.fn(),
    });
    rerender();
    expect(useDraftCanvasBackground.getState().settings['agent-1']).toEqual({
      mode: 'color',
      color: '#0000ff',
    });
  });

  it('carries a widget change into a background save queued after it', async () => {
    const { result } = renderHook(() => {
      useFetchDataOnMount();
      return { background: useCanvasBackground() };
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });
    noteWidgetSettings('agent-1', { title: 'Embed' });
    await act(async () => {
      await result.current.background.update({
        mode: 'color',
        color: '#112233',
      });
    });
    expect(
      mockSaveAgent.mock.calls.at(-1)[0].dsl.globals['sys.widget_settings'],
    ).toEqual({ title: 'Embed' });
    expect(mockSaveAgent.mock.calls.at(-1)[0].dsl.canvas_background).toEqual({
      mode: 'color',
      color: '#112233',
    });
  });

  it('drops a widget change once a restore starts', async () => {
    const { result } = renderHook(() => {
      useFetchDataOnMount();
      return { background: useCanvasBackground() };
    });
    await waitFor(() => {
      expect(useGraphStore.getState().nodes[0]?.position.x).toBe(0);
    });
    noteWidgetSettings('agent-1', { title: 'Embed' });
    let releaseRestore: (value: boolean) => void = () => undefined;
    const restore = queueCanvasRestore(
      'agent-1',
      agent(5).dsl,
      () =>
        new Promise((resolve) => {
          releaseRestore = resolve;
        }),
    );
    let color: Promise<unknown> = Promise.resolve();
    act(() => {
      color = result.current.background.update({
        mode: 'color',
        color: '#112233',
      });
    });
    await act(async () => {
      await Promise.resolve();
      releaseRestore(true);
      await restore;
      await color;
    });
    expect(
      mockSaveAgent.mock.calls.at(-1)[0].dsl.globals['sys.widget_settings'],
    ).toBeUndefined();
  });
});
