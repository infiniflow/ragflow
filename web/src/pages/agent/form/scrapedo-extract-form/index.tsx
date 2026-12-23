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

import { FormContainer } from '@/components/form-container';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form';
import { Switch } from '@/components/ui/switch';
import { useTranslate } from '@/hooks/common-hooks';
import { zodResolver } from '@hookform/resolvers/zod';
import { memo, useId, useMemo } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { initialScrapeDoExtractValues } from '../../constant';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { buildOutputList } from '../../utils/build-output-list';
import { ApiKeyField } from '../components/api-key-field';
import { FormWrapper } from '../components/form-wrapper';
import { Output } from '../components/output';
import { PromptEditor } from '../components/prompt-editor';

export function useScrapeDoFormPartialSchema() {
  const { t } = useTranslate('flow');

  return useMemo(
    () => ({
      api_key: z
        .string()
        .refine((value) => value.trim().length > 0, t('apiKeyRequired')),
      render: z.boolean().optional(),
      super: z.boolean().optional(),
    }),
    [t],
  );
}

export function ScrapeDoWidgets() {
  const { t } = useTranslate('flow');

  return (
    <>
      <ApiKeyField placeholder={t('scrapeDoApiKeyTip')} required></ApiKeyField>
      <RAGFlowFormItem
        name="render"
        label={t('scrapeDoRender')}
        tooltip={t('scrapeDoRenderTip')}
        horizontal={true}
        labelClassName="w-full"
        valueClassName="w-8"
      >
        {(field) => (
          <Switch
            checked={field.value ?? false}
            onCheckedChange={field.onChange}
          />
        )}
      </RAGFlowFormItem>
      <RAGFlowFormItem
        name="super"
        label={t('scrapeDoSuper')}
        tooltip={t('scrapeDoSuperTip')}
        horizontal={true}
        labelClassName="w-full"
        valueClassName="w-8"
      >
        {(field) => (
          <Switch
            checked={field.value ?? false}
            onCheckedChange={field.onChange}
          />
        )}
      </RAGFlowFormItem>
    </>
  );
}

const outputList = buildOutputList(initialScrapeDoExtractValues.outputs);

function ScrapeDoExtractForm({ node }: INextOperatorForm) {
  const urlLabelId = useId();
  const { t } = useTranslate('flow');
  const partialSchema = useScrapeDoFormPartialSchema();
  const FormSchema = useMemo(
    () => z.object({ url: z.string().min(1), ...partialSchema }),
    [partialSchema],
  );
  const values = useFormValues(initialScrapeDoExtractValues, node);
  const form = useForm<z.infer<typeof FormSchema>>({
    defaultValues: values,
    resolver: zodResolver(FormSchema),
    mode: 'onChange',
  });

  useWatchFormChange(node?.id, form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <FormField
            control={form.control}
            name="url"
            render={({ field }) => (
              <FormItem>
                <FormLabel id={urlLabelId} tooltip={t('scrapeDoExtractUrlTip')}>
                  {t('scrapeDoExtractUrl')}
                </FormLabel>
                <FormControl>
                  <PromptEditor
                    {...field}
                    aria-labelledby={urlLabelId}
                    multiLine={false}
                    showToolbar={false}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <ScrapeDoWidgets></ScrapeDoWidgets>
        </FormContainer>
      </FormWrapper>
      <div className="p-5">
        <Output list={outputList} />
      </div>
    </Form>
  );
}

export default memo(ScrapeDoExtractForm);
