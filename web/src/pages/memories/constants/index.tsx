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

import { FormFieldConfig, FormFieldType } from '@/components/dynamic-form';
import { EmbeddingSelect } from '@/pages/dataset/setting/embedding-select';
import { LLMSelect } from '@/pages/dataset/setting/common-item';
import { TFunction } from 'i18next';
export enum MemoryType {
  Raw = 'raw',
  Semantic = 'semantic',
  Episodic = 'episodic',
  Procedural = 'procedural',
}
export const MemoryOptions = (t: TFunction) => [
  { label: t('memories.raw'), value: MemoryType.Raw, locked: true },
  { label: t('memories.semantic'), value: MemoryType.Semantic },
  { label: t('memories.episodic'), value: MemoryType.Episodic },
  { label: t('memories.procedural'), value: MemoryType.Procedural },
];
export const createMemoryFields = (t: TFunction) =>
  [
    {
      name: 'name',
      label: t('memories.name'),
      placeholder: t('memories.memoryNamePlaceholder'),
      required: true,
    },
    {
      name: 'memory_type',
      label: t('memories.memoryType'),
      type: FormFieldType.MultiSelect,
      placeholder: t('memories.descriptionPlaceholder'),
      tooltip: t('memories.memoryTypeTooltip'),
      options: MemoryOptions(t),
      required: true,
      customValidate: (value) => {
        if (!value.includes(MemoryType.Raw) || !value.length) {
          return t('memories.embeddingModelError');
        }
        return true;
      },
    },
    {
      name: 'embd_id',
      label: t('memories.embeddingModel'),
      placeholder: t('memories.selectModel'),
      tooltip: t('memories.embeddingModelTooltip'),
      required: true,
      // hideLabel: true,
      // type: 'custom',
      render: (field) => <EmbeddingSelect field={field} isEdit={false} />,
    },
    {
      name: 'llm_id',
      label: t('memories.llm'),
      placeholder: t('memories.selectModel'),
      required: true,
      type: FormFieldType.Select,
      tooltip: t('memories.llmTooltip'),
      render: (field) => <LLMSelect field={field} isEdit={false} />,
    },
  ] as FormFieldConfig[];

export const defaultMemoryFields = {
  name: '',
  memory_type: [MemoryType.Raw],
  embd_id: '',
  llm_id: '',
};
