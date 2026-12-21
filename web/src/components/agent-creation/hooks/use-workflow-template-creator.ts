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

import { useSetModalState } from '@/hooks/common-hooks';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import { useCreateAgent } from '@/hooks/use-agent-request';
import { AgentCategory } from '@/constants/agent';
import { DSL, IFlowTemplate } from '@/interfaces/database/agent';
import { useCallback, useState } from 'react';
import { FormSchemaType } from '../create-agent-form';
import {
  bindUnboundModel,
  bindUnboundRetrieval,
  collectUnboundRetrievalBindings,
} from '../template-retrieval-binding';

export function useWorkflowTemplateCreator() {
  const { loading, createAgent } = useCreateAgent();
  const { navigateToAgent } = useNavigatePage();
  const {
    visible: creatingVisible,
    hideModal: hideCreatingModal,
    showModal: showCreatingModal,
  } = useSetModalState();
  const [template, setTemplate] = useState<IFlowTemplate>();

  const showCreateDialog = useCallback(
    (record: IFlowTemplate) => {
      setTemplate(record);
      showCreatingModal();
    },
    [showCreatingModal],
  );

  const handleCreate = useCallback(
    async (payload: FormSchemaType) => {
      const dsl = template?.dsl;
      const memoryIds = payload.memory_ids ?? [];
      const modelId = payload.llm_id ?? '';
      const datasetBlocks = collectUnboundRetrievalBindings(dsl).datasetBlocks;
      const datasetBindings = Object.fromEntries(
        datasetBlocks.map((block, index) => [
          block.blockId,
          datasetBlocks.length === 1
            ? (payload.dataset_ids ?? [])
            : (payload.dataset_bindings?.[index] ?? []),
        ]),
      );
      let boundDsl: DSL | Record<string, any> | undefined =
        dsl &&
        (Object.values(datasetBindings).some((ids) => ids.length > 0) ||
          memoryIds.length > 0)
          ? bindUnboundRetrieval(dsl, datasetBindings, memoryIds)
          : dsl;
      boundDsl = bindUnboundModel(boundDsl, modelId);

      const ret = await createAgent({
        title: payload.name,
        dsl: boundDsl,
        avatar: template?.avatar,
        canvas_category: AgentCategory.AgentCanvas,
      });

      if (ret?.code === 0) {
        hideCreatingModal();
        navigateToAgent(ret.data.id, AgentCategory.AgentCanvas)();
      }
    },
    [createAgent, hideCreatingModal, navigateToAgent, template],
  );

  return {
    creatingVisible,
    creatingLoading: loading,
    selectedTemplate: template,
    showCreateDialog,
    hideCreatingModal,
    handleCreate,
  };
}
