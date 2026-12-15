import { useSyncExternalFormErrors } from './pipeline-operator-tabs/use-sync-external-form-errors';
import { Form } from './ui/form';
import { zodResolver } from '@hookform/resolvers/zod';
import { useEffect, type ReactNode } from 'react';
import { useForm, useWatch, type FieldErrors } from 'react-hook-form';
import type { RAGFlowNodeType } from '@/interfaces/database/agent';
import { z } from 'zod';
import { SliderInputFormField } from '@/components/slider-input-form-field';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { useTranslation } from 'react-i18next';
import {
  ImageStrategy,
  extendChunkerImageSchema,
} from './chunker-image-schema';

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

const Schema = extendChunkerImageSchema(z.object({})).passthrough();

export function ChunkerImageForm({
  node,
  onValuesChange,
  externalErrors,
  children,
}: {
  node?: RAGFlowNodeType;
  onValuesChange?: (values: Record<string, unknown>) => void;
  externalErrors?: FieldErrors;
  children?: ReactNode;
}) {
  const { t } = useTranslation();
  const form = useForm({
    defaultValues: node?.data.form ?? {},
    resolver: zodResolver(Schema),
    mode: 'onChange',
  });
  useSyncExternalFormErrors(form, externalErrors);
  const values = useWatch({ control: form.control, disabled: !onValuesChange });
  useEffect(() => {
    onValuesChange?.(form.getValues());
  }, [form, onValuesChange, values]);
  return (
    <Form {...form}>
      <div className="min-w-0 p-4">
        {children}
        <ChunkerImageOptions
          fallback={
            <div className="break-words text-sm text-text-secondary">
              {t('knowledgeConfiguration.noConfigChunkerHint', {
                name: String(node?.data.name ?? '').replace(/\s*Chunker$/, ''),
              })}
            </div>
          }
        />
      </div>
    </Form>
  );
}
