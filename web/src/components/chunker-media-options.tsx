import { SliderInputFormField } from '@/components/slider-input-form-field';
import { ChunkerImageOptions } from '@/components/chunker-image-options';
import { useTranslation } from 'react-i18next';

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
