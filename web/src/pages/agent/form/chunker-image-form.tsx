import { useSyncExternalFormErrors } from '@/components/pipeline-operator-tabs/use-sync-external-form-errors';
import { Form } from '@/components/ui/form';
import { ChunkerImageOptions } from '@/components/chunker-image-options';
import { extendChunkerImageSchema } from '@/components/chunker-image-schema';
import { zodResolver } from '@hookform/resolvers/zod';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import { useFormChangeCallback } from '../hooks/use-form-change-callback';
import { useWatchFormChange } from '../hooks/use-watch-form-change';
import type { INextOperatorForm } from '../interface';
import { FormWrapper } from './components/form-wrapper';

const Schema = extendChunkerImageSchema(z.object({})).passthrough();

export function ChunkerImageForm({
  node,
  onValuesChange,
  externalErrors,
}: INextOperatorForm) {
  const { t } = useTranslation();
  const form = useForm({
    defaultValues: node?.data.form ?? {},
    resolver: zodResolver(Schema),
    mode: 'onChange',
  });
  useSyncExternalFormErrors(form, externalErrors);
  useWatchFormChange(node?.id, form);
  useFormChangeCallback(form, onValuesChange);
  return (
    <Form {...form}>
      <FormWrapper>
        <ChunkerImageOptions
          fallback={
            <div className="p-4 text-sm text-text-secondary">
              {t('knowledgeConfiguration.noConfigChunkerHint', {
                name: String(node?.data.name ?? '').replace(/\s*Chunker$/, ''),
              })}
            </div>
          }
        />
      </FormWrapper>
    </Form>
  );
}
