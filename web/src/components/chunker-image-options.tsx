import { SliderInputFormField } from '@/components/slider-input-form-field';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import type { ReactNode } from 'react';
import { useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { ImageStrategy } from './chunker-image-schema';

export function ChunkerImageOptions({
  children,
  fallback = null,
}: {
  children?: ReactNode;
  fallback?: ReactNode;
}) {
  const { t } = useTranslation();
  const strategy = useWatch({ name: 'image_strategy' });
  if (strategy === undefined) return children ?? fallback;

  const enhanced = strategy === ImageStrategy.References;
  return (
    <>
      <RAGFlowFormItem
        name="image_strategy"
        label={t('knowledgeConfiguration.imageStrategy')}
        description={
          <span role="status" className="mt-1 block text-text-secondary">
            {enhanced
              ? t('knowledgeConfiguration.imageReferencesDescription')
              : t('knowledgeConfiguration.imageStandardDescription')}
          </span>
        }
      >
        <SelectWithSearch
          triggerClassName="!shrink"
          options={[
            {
              label: t('knowledgeConfiguration.imageStandard'),
              value: ImageStrategy.Standard,
            },
            {
              label: t('knowledgeConfiguration.imageReferences'),
              value: ImageStrategy.References,
            },
          ]}
        />
      </RAGFlowFormItem>
      {!enhanced && children}
    </>
  );
}

export function ChunkerMediaOptions() {
  const { t } = useTranslation();
  return (
    <>
      <SliderInputFormField
        name="table_context_size"
        max={256}
        min={0}
        integer
        label={t('knowledgeConfiguration.tableContextWindow')}
        tooltip={t('knowledgeConfiguration.tableContextWindowTip')}
      />
      <ChunkerImageOptions>
        <SliderInputFormField
          name="image_context_size"
          max={256}
          min={0}
          integer
          label={t('knowledgeConfiguration.imageContextWindow')}
          tooltip={t('knowledgeConfiguration.imageContextWindowTip')}
        />
      </ChunkerImageOptions>
    </>
  );
}
