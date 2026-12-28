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
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form';
import { zodResolver } from '@hookform/resolvers/zod';
import { memo, useId } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import { initialAnySearchExtractValues } from '../../constant';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { buildOutputList } from '../../utils/build-output-list';
import { ApiKeyField } from '../components/api-key-field';
import { FormWrapper } from '../components/form-wrapper';
import { Output } from '../components/output';
import { PromptEditor } from '../components/prompt-editor';

export const AnySearchExtractFormPartialSchema = {
  api_key: z.string().optional(),
};

const FormSchema = z.object({
  ...AnySearchExtractFormPartialSchema,
  url: z.string().min(1),
});

export function AnySearchExtractWidgets() {
  const { t } = useTranslation();

  return <ApiKeyField placeholder={t('flow.anySearchApiKeyTip')}></ApiKeyField>;
}

const AnySearchExtractOutputList = buildOutputList(
  initialAnySearchExtractValues.outputs,
);

function AnySearchExtractForm({ node }: INextOperatorForm) {
  const { t } = useTranslation();
  const urlLabelId = useId();
  const defaultValues = useFormValues(initialAnySearchExtractValues, node);
  const form = useForm<z.infer<typeof FormSchema>>({
    defaultValues,
    resolver: zodResolver(FormSchema),
    mode: 'onChange',
  });

  useWatchFormChange(node?.id, form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <AnySearchExtractWidgets></AnySearchExtractWidgets>
          <FormField
            control={form.control}
            name="url"
            render={({ field }) => (
              <FormItem>
                <FormLabel
                  id={urlLabelId}
                  tooltip={t('flow.anySearchExtractUrlTip')}
                >
                  {t('flow.anySearchExtractUrl')}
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
        </FormContainer>
      </FormWrapper>
      <div className="p-5">
        <Output list={AnySearchExtractOutputList}></Output>
      </div>
    </Form>
  );
}

export default memo(AnySearchExtractForm);
