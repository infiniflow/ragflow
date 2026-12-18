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
import { MemoryOptions, MemoryType } from '@/pages/memories/constants';
import { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import { useFetchMemoryMessageList } from '../memory-message/hook';
import { useMemorySettingContext } from './memory-setting-context';

export const memoryModelFormSchema = (t: TFunction) => ({
  embd_id: z.string(),
  llm_id: z.string(),
  memory_type: z.array(z.string()).superRefine((data, ctx) => {
    if (!data.includes(MemoryType.Raw) || !data.length) {
      ctx.addIssue({
        // path: ['memory_type'],
        message: t('memories.embeddingModelError'),
        code: 'custom',
      });
    }
  }),
  memory_size: z.number().int().min(1).optional(),
});
export const defaultMemoryModelForm = {
  embd_id: '',
  llm_id: '',
  memory_type: [],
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
          name: 'memory_type',
          label: t('memories.memoryType'),
          type: FormFieldType.MultiSelect,
          horizontal: true,
          placeholder: t('memories.memoryTypePlaceholder'),
          tooltip: t('memories.memoryTypeTooltip'),
          disabled: readOnly || data?.messages?.total_count > 0,
          options: MemoryOptions(t),
          customValidate: (value) => {
            if (!value.includes(MemoryType.Raw) || !value.length) {
              return t('memories.embeddingModelError');
            }
            return true;
          },
          required: true,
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
