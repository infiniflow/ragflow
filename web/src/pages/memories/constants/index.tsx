import { FormFieldConfig, FormFieldType } from '@/components/dynamic-form';
import { EmbeddingSelect } from '@/pages/dataset/setting/embedding-select';
import { LLMSelect } from '@/pages/dataset/setting/common-item';
import { TFunction } from 'i18next';
// Memory types are the extraction shapes. semantic/episodic/procedural are one
// compilation pipeline (memory_notes) with three shapes, and each is selectable
// on its own: the selection decides what the compiler is asked to produce.
// memory_facts is the separate hindsight-style fact graph.
export enum MemoryType {
  Raw = 'raw',
  Semantic = 'semantic',
  Episodic = 'episodic',
  Procedural = 'procedural',
  Facts = 'memory_facts',
}
export const MemoryOptions = (t: TFunction) => [
  { label: t('memories.raw'), value: MemoryType.Raw, locked: true },
  { label: t('memories.semantic'), value: MemoryType.Semantic },
  { label: t('memories.episodic'), value: MemoryType.Episodic },
  { label: t('memories.procedural'), value: MemoryType.Procedural },
  { label: t('memories.memoryFacts'), value: MemoryType.Facts },
];
// The three shapes of memory_notes are what a memory extracts unless the user
// narrows the selection; matches DefaultMemoryTypes() on the server.
export const defaultMemoryTypes = [
  MemoryType.Semantic,
  MemoryType.Episodic,
  MemoryType.Procedural,
];
// raw is always stored by the API, so the pipeline selector offers only the
// extraction shapes a user can opt into.
export const memoryPipelineOptions = (t: TFunction) =>
  MemoryOptions(t).filter((option) => option.value !== MemoryType.Raw);
// A memory extracts all three shapes of memory_notes by default; memory_facts is
// a second extraction pass and is opt-in. The selection is what the compiler is
// asked to produce, so it belongs in the create form rather than being fixed.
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
