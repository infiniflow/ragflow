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

import { IAgentForm } from '@/interfaces/database/agent';
import { Operator } from '@/pages/agent/constant';
import { AgentFormContext } from '@/pages/agent/context';
import { useAgentToolInitialValues } from '@/pages/agent/hooks/use-agent-tool-initial-values';
import useGraphStore from '@/pages/agent/store';
import { get } from 'lodash';
import { useCallback, useContext, useMemo } from 'react';

export function useGetNodeTools() {
  const node = useContext(AgentFormContext);

  return useMemo(() => {
    const tools: IAgentForm['tools'] = get(node, 'data.form.tools');
    return tools;
  }, [node]);
}

export function useUpdateAgentNodeTools() {
  const { generateAgentToolId, updateNodeForm } = useGraphStore(
    (state) => state,
  );
  const node = useContext(AgentFormContext)!;
  const tools = useGetNodeTools();
  const { initializeAgentToolValues } = useAgentToolInitialValues();

  const updateNodeTools = useCallback(
    (value: string) => {
      if (!node?.id) return;

      // Toggle — every tool (Retrieval included) is single-instance: the
      // same tool can never be added to one Agent node twice. Selecting an
      // already-added tool removes it.
      updateNodeForm(
        node.id,
        tools.some((x) => x.component_name === value)
          ? tools.filter((x) => x.component_name !== value)
          : [
              ...tools,
              {
                component_name: value,
                name: value,
                params: initializeAgentToolValues(value as Operator),
                id: generateAgentToolId(value),
              },
            ],
        ['tools'],
      );
    },
    [
      generateAgentToolId,
      initializeAgentToolValues,
      node?.id,
      tools,
      updateNodeForm,
    ],
  );

  return { updateNodeTools };
}

export function useDeleteAgentNodeTools() {
  const { updateNodeForm } = useGraphStore((state) => state);
  const tools = useGetNodeTools();
  const node = useContext(AgentFormContext);

  const deleteNodeTool = useCallback(
    (toolId: string) => () => {
      const nextTools = tools.filter((x) => x.id !== toolId);

      if (node?.id) {
        updateNodeForm(node?.id, nextTools, ['tools']);
      }
    },
    [node?.id, tools, updateNodeForm],
  );

  return { deleteNodeTool };
}
