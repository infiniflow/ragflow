import { act, renderHook, waitFor } from '@testing-library/react';
import { useDraftCanvasBackground } from '@/components/canvas/canvas-background';
import useGraphStore from '../store';
import { useCanvasBackground } from './use-canvas-background';
import { useFetchDataOnMount } from './use-fetch-data';
import { useSaveGraph } from './use-save-graph';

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
    useDraftCanvasBackground.setState({ agentId: undefined, setting: null });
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
});
