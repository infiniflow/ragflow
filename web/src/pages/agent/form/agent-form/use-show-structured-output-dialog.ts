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

import { JSONSchema } from '@/components/jsonjoy-builder';
import { AgentStructuredOutputField } from '@/constants/agent';
import { useSetModalState } from '@/hooks/common-hooks';
import { useCallback } from 'react';
import { initialAgentValues } from '../../constant';
import useGraphStore from '../../store';

export function useShowStructuredOutputDialog(nodeId?: string) {
  const {
    visible: structuredOutputDialogVisible,
    showModal: showStructuredOutputDialog,
    hideModal: hideStructuredOutputDialog,
  } = useSetModalState();
  const { updateNodeForm } = useGraphStore((state) => state);

  const handleStructuredOutputDialogOk = useCallback(
    (values: JSONSchema) => {
      // Sync data to canvas
      if (nodeId) {
        updateNodeForm(nodeId, values, ['outputs', AgentStructuredOutputField]);
      }
      hideStructuredOutputDialog();
    },
    [hideStructuredOutputDialog, nodeId, updateNodeForm],
  );

  return {
    structuredOutputDialogVisible,
    showStructuredOutputDialog,
    hideStructuredOutputDialog,
    handleStructuredOutputDialogOk,
  };
}

export function useHandleShowStructuredOutput(nodeId?: string) {
  const updateNodeForm = useGraphStore((state) => state.updateNodeForm);

  const handleShowStructuredOutput = useCallback(
    (val: boolean) => {
      if (nodeId) {
        if (val) {
          updateNodeForm(nodeId, {}, ['outputs', AgentStructuredOutputField]);
        } else {
          updateNodeForm(nodeId, initialAgentValues.outputs, ['outputs']);
        }
      }
    },
    [nodeId, updateNodeForm],
  );

  return {
    handleShowStructuredOutput,
  };
}
