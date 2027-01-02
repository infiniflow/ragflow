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

import { useEffect, useRef } from 'react';
import { UseFormReturn, useWatch } from 'react-hook-form';
import { useCanvasReadonly } from '../../context';
import useGraphStore from '../../store';
import { contextDevToolOverride } from '../../utils/canvas-checklist/api-key';
import { isContextDevToolRecord } from '../../utils/contextdev-tool-name';

export function useWatchFormChange(form?: UseFormReturn<any>) {
  const values = useWatch({ control: form?.control });
  const readOnly = useCanvasReadonly();

  const {
    clickedToolId,
    clickedNodeId,
    findUpstreamNodeById,
    getAgentToolById,
    updateAgentToolById,
    updateNodeForm,
  } = useGraphStore();

  // Returning to the original key makes RHF pristine, but must undo an earlier autosave.
  const previousKey = useRef(values?.api_key);
  useEffect(() => {
    const key: unknown = values?.api_key;
    const keyChanged = previousKey.current !== key;
    previousKey.current = key;
    const agentNode = findUpstreamNodeById(clickedNodeId);
    if (!agentNode) return;

    const tool = getAgentToolById(clickedToolId, agentNode);
    if (tool && isContextDevToolRecord(tool)) {
      if (readOnly || !keyChanged || typeof key !== 'string') return;

      const agentForm = agentNode.data.form;
      const override = contextDevToolOverride(
        tool,
        agentForm?.tool_params,
        agentForm?.tools ?? [],
      );
      if (override) {
        if (override.isContextDev && override.params.api_key !== key) {
          updateNodeForm(agentNode.id, key, [
            'tool_params',
            override.name,
            'api_key',
          ]);
        }
      } else if (tool.params?.api_key !== key) {
        updateAgentToolById(agentNode, clickedToolId, {
          params: { ...tool.params, api_key: key },
        });
      }
      return;
    }

    // Manually triggered form updates are synchronized to the canvas
    if (form?.formState.isDirty) {
      updateAgentToolById(agentNode, clickedToolId, {
        params: {
          ...(values ?? {}),
        },
      });
    }
  }, [
    clickedNodeId,
    clickedToolId,
    findUpstreamNodeById,
    form,
    form?.formState.isDirty,
    getAgentToolById,
    readOnly,
    updateAgentToolById,
    updateNodeForm,
    values,
  ]);
}
