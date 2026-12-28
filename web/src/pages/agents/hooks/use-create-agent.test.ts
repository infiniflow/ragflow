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

import { act, renderHook } from '@testing-library/react';
import { AgentCategory, FlowType } from '@/constants/agent';
import { useCreateAgentOrPipeline } from './use-create-agent';

jest.mock('@/hooks/common-hooks', () => ({
  useSetModalState: jest.fn(),
}));

jest.mock('@/hooks/logic-hooks/navigate-hooks', () => ({
  useNavigatePage: jest.fn(),
}));

jest.mock('@/hooks/use-agent-request', () => ({
  useCreateAgent: jest.fn(),
}));

jest.mock('@/pages/agent/utils/dsl-bridge', () => ({
  initialEmptyDsl: jest.fn(() => ({})),
}));

// eslint-disable-next-line @typescript-eslint/no-var-requires
const mockCommonHooks = require('@/hooks/common-hooks');
// eslint-disable-next-line @typescript-eslint/no-var-requires
const mockNavigateHooks = require('@/hooks/logic-hooks/navigate-hooks');
// eslint-disable-next-line @typescript-eslint/no-var-requires
const mockAgentRequest = require('@/hooks/use-agent-request');
// eslint-disable-next-line @typescript-eslint/no-var-requires
const mockDslBridge = require('@/pages/agent/utils/dsl-bridge');

const hideCreatingModal = jest.fn();
const createAgent = jest.fn();
const navigate = jest.fn();
const navigateToAgent = jest.fn(() => navigate);

const CreateScenarios = [
  {
    flowType: FlowType.Agent,
    canvasCategory: AgentCategory.AgentCanvas,
  },
  {
    flowType: FlowType.Flow,
    canvasCategory: AgentCategory.DataflowCanvas,
  },
];

beforeEach(() => {
  jest.clearAllMocks();
  mockCommonHooks.useSetModalState.mockReturnValue({
    visible: true,
    hideModal: hideCreatingModal,
    showModal: jest.fn(),
  });
  mockNavigateHooks.useNavigatePage.mockReturnValue({ navigateToAgent });
  mockAgentRequest.useCreateAgent.mockReturnValue({
    loading: false,
    createAgent,
  });
});

describe('useCreateAgentOrPipeline', () => {
  it.each(CreateScenarios)(
    'navigates $flowType to its canvas after creation',
    async ({ flowType, canvasCategory }) => {
      createAgent.mockResolvedValue({
        code: 0,
        data: { id: 'canvas-id' },
      });

      const { result } = renderHook(() => useCreateAgentOrPipeline());
      await act(async () => {
        await result.current.handleCreateAgentOrPipeline({
          name: 'New agent',
          type: flowType,
        });
      });

      expect(createAgent).toHaveBeenCalledWith({
        title: 'New agent',
        dsl: {},
        canvas_category: canvasCategory,
      });
      expect(mockDslBridge.initialEmptyDsl).toHaveBeenCalledWith(
        flowType === FlowType.Agent,
      );
      expect(hideCreatingModal).toHaveBeenCalled();
      expect(navigateToAgent).toHaveBeenCalledWith('canvas-id', canvasCategory);
      expect(navigate).toHaveBeenCalledTimes(1);
    },
  );

  it('stays on the list when creation fails', async () => {
    createAgent.mockResolvedValue({ code: 1 });

    const { result } = renderHook(() => useCreateAgentOrPipeline());
    await act(async () => {
      await result.current.handleCreateAgentOrPipeline({
        name: 'New agent',
        type: FlowType.Agent,
      });
    });

    expect(hideCreatingModal).not.toHaveBeenCalled();
    expect(navigateToAgent).not.toHaveBeenCalled();
    expect(navigate).not.toHaveBeenCalled();
  });
});
