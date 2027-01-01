/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import message from '@/components/ui/message';
import { act, renderHook } from '@testing-library/react';
import useGraphStore from '../store';
import * as checklist from '../utils/canvas-checklist';
import { resetCanvasDraftQueueForTests } from '@/hooks/canvas-draft-queue';
import {
  useSaveGraph,
  useSaveGraphBeforeOpeningDebugDrawer,
} from './use-save-graph';

const mockSaveAgent = jest.fn();
const mockBuildDslData = jest.fn();
const mockLoadDepartingCanvasDsl = jest.fn();

const mockResolveValidIds = jest.fn().mockResolvedValue(new Set(['model']));
jest.mock('@/hooks/use-llm-request', () => ({
  useModelValidIds: () => ({ resolveValidIds: mockResolveValidIds }),
}));
jest.mock('@/components/model-tree-select', () => ({
  ModelTypeMap: { llm_id: ['chat'] },
}));

jest.mock('@/hooks/use-agent-request', () => ({
  useFetchAgent: () => ({ data: { title: 'Draft' } }),
  useSaveAgent: () => ({ saveAgent: mockSaveAgent, loading: false }),
}));
jest.mock('./use-build-dsl', () => ({
  useBuildDslData: () => ({ buildDslData: mockBuildDslData }),
}));
jest.mock('./canvas-background-detail', () => ({
  loadDepartingCanvasDsl: (...args: unknown[]) =>
    mockLoadDepartingCanvasDsl(...args),
}));
jest.mock('react-router', () => ({ useParams: () => ({ id: 'agent-1' }) }));
jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn() },
}));
jest.mock('@/locales/config', () => ({
  __esModule: true,
  default: { t: (key: string) => key },
}));

jest.mock('../utils/canvas-checklist', () => {
  const actual = jest.requireActual('../utils/canvas-checklist');
  return {
    ...actual,
    collectCanvasIssues: jest.fn(actual.collectCanvasIssues),
  };
});

const node = (label: string, form: Record<string, unknown>) =>
  ({ id: `${label}:1`, data: { label, name: label, form } }) as any;

describe('Run preflight', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    resetCanvasDraftQueueForTests();
    mockSaveAgent.mockResolvedValue({ code: 0 });
    mockLoadDepartingCanvasDsl.mockReset();
    mockBuildDslData.mockImplementation((nodes, _params, surface) => ({
      nodes,
      edges: surface?.edges,
    }));
    useGraphStore.setState({ nodes: [], edges: [], editedNodeFormIds: [] });
  });

  it('blocks any run-blocking issue before saving or opening chat', async () => {
    jest.mocked(checklist.collectCanvasIssues).mockReturnValueOnce([
      {
        nodeId: 'future-node',
        nodeName: 'Future block',
        operatorLabel: 'Future',
        type: checklist.CanvasIssueType.MissingRequired,
        messageKey: 'future.emptyEntry',
        blocksRun: true,
      },
    ]);
    const show = jest.fn();
    const { result } = renderHook(() =>
      useSaveGraphBeforeOpeningDebugDrawer(show),
    );
    await act(async () => {
      await result.current.handleRun();
    });
    expect(message.error).toHaveBeenCalledWith(
      'Future block: future.emptyEntry',
    );
    expect(mockSaveAgent).not.toHaveBeenCalled();
    expect(show).not.toHaveBeenCalled();
  });

  it.each([{}, { content: [] }, { content: ['hello', ''] }, { text: '' }])(
    'rejects incomplete Message %j without opening chat',
    async (form) => {
      useGraphStore.setState({ nodes: [node('Message', form)] });
      const show = jest.fn();
      const { result } = renderHook(() =>
        useSaveGraphBeforeOpeningDebugDrawer(show),
      );
      await act(async () => {
        await result.current.handleRun();
      });
      expect(message.error).toHaveBeenCalledWith('Message: flow.messageMsg');
      expect(show).not.toHaveBeenCalled();
    },
  );

  it('reads current nodes at click time and accepts valid text without gating advisory issues', async () => {
    useGraphStore.setState({ nodes: [node('Message', {})] });
    const show = jest.fn();
    const { result } = renderHook(() =>
      useSaveGraphBeforeOpeningDebugDrawer(show),
    );
    useGraphStore.setState({
      nodes: [node('Message', { text: 'hello' }), node('Parser', {})],
    });
    await act(async () => {
      await result.current.handleRun();
    });
    expect(message.error).not.toHaveBeenCalled();
    expect(mockSaveAgent).toHaveBeenCalled();
    expect(show).toHaveBeenCalledTimes(1);
  });

  it.each([
    { content: ['hello'] },
    { content: 'hello' },
    { text: 'hello', content: [] },
  ])('opens chat for valid Message %j', async (form) => {
    useGraphStore.setState({ nodes: [node('Message', form)] });
    const show = jest.fn();
    const { result } = renderHook(() =>
      useSaveGraphBeforeOpeningDebugDrawer(show),
    );
    await act(async () => {
      await result.current.handleRun();
    });
    expect(message.error).not.toHaveBeenCalled();
    expect(show).toHaveBeenCalledTimes(1);
  });

  it('still saves drafts with incomplete Message content', async () => {
    useGraphStore.setState({ nodes: [node('Message', { content: [''] })] });
    const { result } = renderHook(() => useSaveGraph());
    await act(async () => {
      await result.current.saveGraph();
    });
    expect(mockSaveAgent).toHaveBeenCalled();
    expect(message.error).not.toHaveBeenCalled();
  });

  it('leaves publish validation errors to the global request interceptor', async () => {
    const response = {
      code: 102,
      message:
        '[Compiler] Compilation Template Group does not support empty value',
    };
    mockSaveAgent.mockResolvedValueOnce(response);
    const { result } = renderHook(() => useSaveGraph());
    let saveResult: unknown;

    await act(async () => {
      saveResult = await result.current.saveGraph(undefined, undefined, true);
    });

    expect(saveResult).toBe(response);
    expect(mockSaveAgent).toHaveBeenCalledWith(
      expect.objectContaining({ release: 'true' }),
    );
    expect(message.error).not.toHaveBeenCalled();
  });

  it('reports DSL build exceptions and resolves the save promise', async () => {
    mockBuildDslData.mockImplementationOnce(() => {
      throw new Error('Unable to build agent DSL');
    });
    const { result } = renderHook(() => useSaveGraph());
    let saveResult: unknown;

    await act(async () => {
      saveResult = await result.current.saveGraph();
    });

    expect(saveResult).toBeUndefined();
    expect(message.error).toHaveBeenCalledWith('Unable to build agent DSL');
    expect(mockSaveAgent).not.toHaveBeenCalled();
  });

  it('reports rejected agent save requests and resolves the save promise', async () => {
    mockSaveAgent.mockRejectedValueOnce(new Error('Unable to save agent'));
    const { result } = renderHook(() => useSaveGraph());
    let saveResult: unknown;

    await act(async () => {
      saveResult = await result.current.saveGraph();
    });

    expect(saveResult).toBeUndefined();
    expect(message.error).toHaveBeenCalledWith('Unable to save agent');
  });

  it('does not save a canvas that changed during model validation', async () => {
    useGraphStore.setState({
      nodes: [node('Agent', { llm_id: 'model' })],
      canvasLoadEpoch: 1,
    });
    mockResolveValidIds.mockImplementationOnce(async () => {
      useGraphStore.setState({ canvasLoadEpoch: 2 });
      return new Set(['model']);
    });
    const show = jest.fn();
    const { result } = renderHook(() =>
      useSaveGraphBeforeOpeningDebugDrawer(show),
    );

    await act(async () => {
      await result.current.handleRun();
    });

    expect(mockSaveAgent).not.toHaveBeenCalled();
    expect(show).not.toHaveBeenCalled();
    expect(message.error).not.toHaveBeenCalled();
  });

  it('saves the edges Run already validated when the live graph changes', async () => {
    const checkedEdges = [{ id: 'kept' }];
    useGraphStore.setState({
      nodes: [node('Agent', { llm_id: 'model' })],
      edges: checkedEdges,
      canvasLoadEpoch: 1,
    });
    mockResolveValidIds.mockImplementationOnce(async () => {
      useGraphStore.setState({ edges: [] });
      return new Set(['model']);
    });
    const show = jest.fn();
    const { result } = renderHook(() =>
      useSaveGraphBeforeOpeningDebugDrawer(show),
    );

    await act(async () => {
      await result.current.handleRun();
    });

    expect(mockBuildDslData).toHaveBeenCalledWith(
      expect.any(Array),
      undefined,
      expect.objectContaining({
        edges: checkedEdges,
        lockCheckedGraph: true,
      }),
    );
    expect(mockSaveAgent).toHaveBeenCalled();
    expect(show).toHaveBeenCalledTimes(1);
  });

  it('sends a newer draft only after the background save already in flight', async () => {
    let releaseSave: (result: { code: number }) => void = () => {};
    mockSaveAgent.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          releaseSave = resolve;
        }),
    );
    let graph = 'N0';
    mockBuildDslData.mockImplementation(() => ({ graph }));
    const { result } = renderHook(() => useSaveGraph());
    let firstSave: Promise<unknown> = Promise.resolve();
    await act(async () => {
      firstSave = result.current.saveGraph();
      await Promise.resolve();
    });
    expect(mockSaveAgent).toHaveBeenCalledTimes(1);
    expect(mockSaveAgent.mock.calls[0][0].dsl).toEqual({ graph: 'N0' });
    expect(mockSaveAgent.mock.calls[0][0].title).toBe('Draft');

    graph = 'N1';
    let secondSave: Promise<unknown> = Promise.resolve();
    await act(async () => {
      secondSave = result.current.saveGraph();
      await Promise.resolve();
    });
    expect(mockSaveAgent).toHaveBeenCalledTimes(1);

    await act(async () => {
      releaseSave({ code: 0 });
      await firstSave;
      await secondSave;
    });

    expect(mockSaveAgent).toHaveBeenCalledTimes(2);
    expect(mockSaveAgent.mock.calls[1][0].dsl).toEqual({ graph: 'N1' });
  });

  it('omits the title and skips a departure snapshot superseded by a newer draft', async () => {
    const { result } = renderHook(() => useSaveGraph());
    await act(async () => {
      await result.current.saveGraph();
    });
    mockSaveAgent.mockClear();

    await act(async () => {
      await result.current.saveGraph(
        undefined,
        undefined,
        undefined,
        true,
        undefined,
        { omitTitle: true, expectedDraftEpoch: 0 },
      );
    });

    expect(mockSaveAgent).not.toHaveBeenCalled();
  });

  it('patches a background onto the saved graph instead of the live one', async () => {
    const savedGraph = {
      nodes: [{ id: 'saved' }],
      edges: [{ id: 'saved-edge' }],
    };
    useGraphStore.setState({
      nodes: [{ id: 'live' } as never],
      edges: [{ id: 'live-edge' } as never],
    });
    mockLoadDepartingCanvasDsl.mockResolvedValue({
      graph: savedGraph,
      components: {},
      globals: {},
      variables: {},
    });
    const { result } = renderHook(() => useSaveGraph());

    await act(async () => {
      await result.current.saveGraph(
        undefined,
        undefined,
        undefined,
        true,
        undefined,
        {
          omitTitle: true,
          backgroundOnly: true,
          canvasBackground: { mode: 'color', color: '#ff0000' } as never,
        },
      );
    });

    expect(mockBuildDslData).not.toHaveBeenCalled();
    expect(mockSaveAgent).toHaveBeenCalledWith({
      id: 'agent-1',
      autosave: true,
      dsl: {
        graph: savedGraph,
        components: {},
        globals: {},
        variables: {},
        canvasBackground: { mode: 'color', color: '#ff0000' },
      },
    });
  });

  it('keeps a newer draft saved while a background write is in flight', async () => {
    let releaseSave: (result: { code: number }) => void = () => {};
    mockSaveAgent.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          releaseSave = resolve;
        }),
    );
    mockLoadDepartingCanvasDsl.mockResolvedValue({
      graph: { nodes: [{ id: 'N0' }], edges: [] },
      components: { kept: { obj: { component_name: 'Begin' } } },
    });
    const { result } = renderHook(() => useSaveGraph());
    let backgroundSave: Promise<unknown> = Promise.resolve();
    await act(async () => {
      backgroundSave = result.current.saveGraph(
        undefined,
        undefined,
        undefined,
        true,
        undefined,
        {
          backgroundOnly: true,
          canvasBackground: { mode: 'color', color: '#ff0000' } as never,
        },
      );
      await Promise.resolve();
    });
    expect(mockSaveAgent.mock.calls[0][0].dsl.graph.nodes).toEqual([
      { id: 'N0' },
    ]);
    expect(mockSaveAgent.mock.calls[0][0].dsl.components).toEqual({
      kept: { obj: { component_name: 'Begin' } },
    });

    mockBuildDslData.mockImplementation(() => ({
      graph: { nodes: [{ id: 'N1' }] },
    }));
    let manualSave: Promise<unknown> = Promise.resolve();
    await act(async () => {
      manualSave = result.current.saveGraph();
      await Promise.resolve();
    });
    expect(mockSaveAgent).toHaveBeenCalledTimes(1);

    await act(async () => {
      releaseSave({ code: 0 });
      await backgroundSave;
      await manualSave;
    });
    expect(mockSaveAgent).toHaveBeenCalledTimes(2);
    expect(mockSaveAgent.mock.calls[1][0].dsl).toEqual({
      graph: { nodes: [{ id: 'N1' }] },
    });
  });

  it('validates explicit nextNodes before opening chat', async () => {
    useGraphStore.setState({
      nodes: [node('Message', { content: ['hello'] })],
    });
    const show = jest.fn();
    const { result } = renderHook(() =>
      useSaveGraphBeforeOpeningDebugDrawer(show),
    );
    await act(async () => {
      await result.current.handleRun([node('Message', { content: [''] })]);
    });
    expect(show).not.toHaveBeenCalled();
  });
});
