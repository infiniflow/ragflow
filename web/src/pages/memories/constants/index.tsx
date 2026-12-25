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
// Memory types are the extraction pipelines: raw stores the conversation as it
// arrived, memory_facts compiles it into the hindsight-style fact graph. The
// former semantic/episodic/procedural shapes merged into memory_facts.
export enum MemoryType {
  Raw = 'raw',
  Facts = 'memory_facts',
}
export const MemoryOptions = (t: TFunction) => [
  { label: t('memories.raw'), value: MemoryType.Raw, locked: true },
  { label: t('memories.memoryFacts'), value: MemoryType.Facts },
];
// memory_facts is what a memory runs unless the user narrows the selection;
// matches DefaultMemoryTypes() on the server.
export const defaultMemoryTypes = [MemoryType.Facts];
// raw is always stored by the API, so the pipeline selector offers only the
// extraction pipeline a user can opt into. The built-in tag mirrors the dataset
// parser dropdown's leaf label (name + built-in badge).
export const memoryPipelineOptions = (t: TFunction) =>
  MemoryOptions(t)
    .filter((option) => option.value !== MemoryType.Raw)
    .map((option) => ({
      ...option,
      suffix: (
        <span className="ml-1 rounded-md bg-bg-card px-1.5 py-0.5 text-xs text-text-secondary">
          {t('knowledgeConfiguration.builtInSuffix').trim()}
        </span>
      ),
    }));
// The selection is what the compiler is asked to produce, so it belongs in the
// create form rather than being fixed.
export const createMemoryFields = (t: TFunction) =>
  [
    {
      name: 'name',
      label: t('memories.name'),
      placeholder: t('memories.memoryNamePlaceholder'),
      required: true,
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
    {
      name: 'memory_type',
      label: t('memories.memoryPipeline'),
      tooltip: t('memories.memoryPipelineTip'),
      type: FormFieldType.MultiSelect,
      options: memoryPipelineOptions(t),
      defaultValue: defaultMemoryTypes,
    },
  ] as FormFieldConfig[];

export const defaultMemoryFields = {
  name: '',
  embd_id: '',
  llm_id: '',
  memory_type: defaultMemoryTypes,
};
