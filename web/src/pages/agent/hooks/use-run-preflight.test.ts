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
import {
  useSaveGraph,
  useSaveGraphBeforeOpeningDebugDrawer,
} from './use-save-graph';

const mockSaveAgent = jest.fn();
const mockBuildDslData = jest.fn();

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
    mockSaveAgent.mockResolvedValue({ code: 0 });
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
