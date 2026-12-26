import { AgentKeys } from '@/hooks/use-agent-request';
import { CanvasBackgroundMode } from '@/interfaces/database/agent';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderHook } from '@testing-library/react';
import { Operator } from '../constant';
import useGraphStore from '../store';
import { canvasSaveBaseDsl, useBuildDslData } from './use-build-dsl';

const mockUseFetchAgent = jest.fn();

jest.mock('@/hooks/use-agent-request', () => ({
  AgentKeys: {
    detail: (agentId?: string) => ['fetchAgentDetail', agentId],
  },
  useFetchAgent: () => mockUseFetchAgent(),
}));

jest.mock('react-router', () => ({
  useParams: () => ({ id: 'agent-a' }),
}));

function dslWith(
  variables: Record<string, { type: string; value: string }>,
  globals: Record<string, string> = { 'sys.query': 'kept' },
) {
  return {
    components: {},
    history: [],
    retrieval: [],
    globals,
    variables,
  };
}

const removed = { removed: { type: 'line', value: 'gone' } };
const kept = { topic: { type: 'line', value: 'tax' } };

describe('canvasSaveBaseDsl', () => {
  it('prefers the dsl loaded for a canvas that has already left', () => {
    const fetched = dslWith(kept);
    const cached = dslWith(removed);
    const rendered = dslWith(removed, { 'sys.query': 'render' });

    expect(
      canvasSaveBaseDsl(fetched as never, undefined, rendered as never),
    ).toBe(fetched);
    expect(
      canvasSaveBaseDsl(fetched as never, cached as never, rendered as never),
    ).toBe(fetched);
    expect(
      canvasSaveBaseDsl(undefined, cached as never, rendered as never),
    ).toBe(cached);
    expect(canvasSaveBaseDsl(undefined, undefined, rendered as never)).toBe(
      rendered,
    );
  });
});

describe('useBuildDslData', () => {
  let queryClient = new QueryClient();

  beforeEach(() => {
    queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    useGraphStore.setState({
      nodes: [{ id: 'on-screen' } as never],
      edges: [{ id: 'live-edge' } as never],
      canvasBackground: { mode: CanvasBackgroundMode.Default },
      canvasLoadEpoch: 9,
      canvasAppliedEpoch: 0,
    });
  });

  afterEach(() => {
    useGraphStore.setState({
      nodes: [],
      edges: [],
      canvasBackground: { mode: CanvasBackgroundMode.Default },
      canvasLoadEpoch: 0,
      canvasAppliedEpoch: 0,
    });
  });

  function wrapper({ children }: { children: JSX.Element }) {
    return (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );
  }

  it('builds the leave flush from the loaded dsl and the captured surface', () => {
    const fetched = dslWith(kept, { 'sys.query': 'fresh' });
    const cached = dslWith(removed, { 'sys.query': 'cache' });
    const rendered = dslWith(removed, { 'sys.query': 'render' });
    const cachedFlow = { dsl: cached };
    queryClient.setQueryData(AgentKeys.detail('agent-a'), cachedFlow);
    mockUseFetchAgent.mockReturnValue({
      data: { dsl: rendered },
      loading: false,
      refetch: jest.fn(),
    });

    const { result } = renderHook(() => useBuildDslData(), {
      wrapper: wrapper as never,
    });
    const background = {
      mode: CanvasBackgroundMode.Color,
      color: '#f4f4f5',
    };
    const captured = {
      id: 'note:1',
      data: { label: Operator.Note },
    };
    const saved = result.current.buildDslData([captured as never], undefined, {
      edges: [],
      canvasBackground: background,
      dsl: fetched as never,
    });

    expect(saved.variables).toEqual(kept);
    expect(saved.globals).toEqual({ 'sys.query': 'fresh' });
    expect(saved.globals).not.toHaveProperty('canvasBackground');
    expect(saved.canvasBackground).toEqual(background);
    expect(saved.graph).toEqual({ nodes: [captured], edges: [] });
    expect(queryClient.getQueryData(AgentKeys.detail('agent-a'))).toBe(
      cachedFlow,
    );
    expect(useGraphStore.getState().nodes).toEqual([{ id: 'on-screen' }]);
    expect(useGraphStore.getState().canvasLoadEpoch).toBe(9);
  });
});
