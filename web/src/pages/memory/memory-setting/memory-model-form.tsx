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

import { FormFieldType, RenderField } from '@/components/dynamic-form';
import { ModelTreeSelect } from '@/components/model-tree-select';
import { EmbeddingSelect } from '@/pages/dataset/setting/embedding-select';
import { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import { useFetchMemoryMessageList } from '../memory-message/hook';
import { useMemorySettingContext } from './memory-setting-context';

// Extraction is no longer configured per memory: semantic, episodic and
// procedural are built-in pipelines that always run, so the form only carries
// the models and the capacity.
export const memoryModelFormSchema = (_t: TFunction) => ({
  embd_id: z.string(),
  llm_id: z.string(),
  // Optional: empty turns off both jobs the decision model does (consolidation
  // pre-screen and recall reranking). The field is clearable, and an empty
  // value is what the backend reads as "no model".
  decision_id: z.string().optional(),
  // Optional fallback reranker, used only when no decision model is chosen.
  rerank_id: z.string().optional(),
  // The backend accepts a positive byte budget only (0 < size <= limit), and
  // the field renders with min=1/step=1; leaving it unset keeps the stored
  // default instead of submitting zero.
  memory_size: z.number().int().min(1).optional(),
});
export const defaultMemoryModelForm = {
  embd_id: '',
  llm_id: '',
  decision_id: '',
  rerank_id: '',
  memory_size: undefined,
};
export const MemoryModelForm = ({
  readOnly = false,
}: {
  readOnly?: boolean;
}) => {
  const { t } = useTranslation();
  const { data } = useFetchMemoryMessageList();
  const { data: configData } = useMemorySettingContext();
  const resourceTenantId = configData?.tenant_id;
  const accessUserId = configData?.user_id;
  return (
    <>
      <RenderField
        field={{
          name: 'embd_id',
          label: t('memories.embeddingModel'),
          placeholder: t('memories.selectModel'),
          required: true,
          horizontal: true,
          type: FormFieldType.Custom,
          disabled: true,
          render: (field) => (
            <EmbeddingSelect
              field={field}
              isEdit={false}
              disabled={readOnly || data?.messages?.total_count > 0}
              resourceTenantId={resourceTenantId}
              accessUserId={accessUserId}
            />
          ),

          tooltip: t('memories.embeddingModelTooltip'),
        }}
      />
      <RenderField
        field={{
          name: 'llm_id',
          label: t('memories.llm'),
          required: true,
          horizontal: true,
          type: FormFieldType.Custom,
          disabled: readOnly || data?.messages?.total_count > 0,
          render: (field) => (
            <ModelTreeSelect
              value={field.value}
              onChange={field.onChange}
              disabled={readOnly || data?.messages?.total_count > 0}
              placeholder={t('memories.selectModel')}
              resourceTenantId={resourceTenantId}
              accessUserId={accessUserId}
            />
          ),
          tooltip: t('memories.llmTooltip'),
        }}
      />
      <RenderField
        field={{
          name: 'decision_id',
          label: t('memories.decisionModel'),
          horizontal: true,
          type: FormFieldType.Custom,
          disabled: readOnly,
          render: (field) => (
            // A decision model is its own model type: it answers with label
            // probabilities, which is what both consolidation screening and
            // recall reranking read. Offering a chat model here was the bug.
            <ModelTreeSelect
              value={field.value || undefined}
              onChange={(value) => field.onChange(value ?? '')}
              modelTypes={['decision']}
              allowClear
              disabled={readOnly}
              placeholder={t('memories.selectModel')}
              resourceTenantId={resourceTenantId}
              accessUserId={accessUserId}
            />
          ),
          tooltip: t('memories.decisionModelTooltip'),
        }}
      />
      <RenderField
        field={{
          name: 'rerank_id',
          label: t('memories.rerankModel'),
          horizontal: true,
          type: FormFieldType.Custom,
          disabled: readOnly,
          render: (field) => (
            <ModelTreeSelect
              value={field.value || undefined}
              onChange={(value) => field.onChange(value ?? '')}
              modelTypes={['rerank']}
              allowClear
              disabled={readOnly}
              placeholder={t('memories.selectModel')}
              resourceTenantId={resourceTenantId}
              accessUserId={accessUserId}
            />
          ),
          tooltip: t('memories.rerankModelTooltip'),
        }}
      />
      <RenderField
        field={{
          name: 'memory_size',
          label: t('memory.config.memorySize') + ' (Bytes)',
          type: FormFieldType.Number,
          horizontal: true,
          tooltip: t('memory.config.memorySizeTooltip'),
          required: false,
          disabled: readOnly,
          fieldConfig: { min: 1, step: 1 },
        }}
      />
    </>
  );
};
