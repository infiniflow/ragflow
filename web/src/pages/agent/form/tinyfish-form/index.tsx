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
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { TopNFormField } from '@/components/top-n-item';
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
  useFormField,
} from '@/components/ui/form';
import { Input } from '@/components/ui/input';
import { useTranslate } from '@/hooks/common-hooks';
import { zodResolver } from '@hookform/resolvers/zod';
import {
  type ComponentPropsWithoutRef,
  type ComponentRef,
  forwardRef,
  memo,
  useMemo,
} from 'react';
import { useForm, useFormContext } from 'react-hook-form';
import { z } from 'zod';
import {
  TinyFishDomainType,
  initialTinyFishSearchValues,
} from '../../constant';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { buildOutputList } from '../../utils/build-output-list';
import { ApiKeyField } from '../components/api-key-field';
import { FormWrapper } from '../components/form-wrapper';
import { Output } from '../components/output';
import { QueryVariable } from '../components/query-variable';

const TinyFishDomainTypeLabelKeys: Record<TinyFishDomainType, string> = {
  [TinyFishDomainType.Web]: 'tinyFishDomainTypeWeb',
  [TinyFishDomainType.News]: 'tinyFishDomainTypeNews',
  [TinyFishDomainType.ResearchPaper]: 'tinyFishDomainTypeResearchPaper',
};

const LabeledSelect = forwardRef<
  ComponentRef<typeof SelectWithSearch>,
  ComponentPropsWithoutRef<typeof SelectWithSearch>
>(function LabeledSelect(props, ref) {
  const { formItemId } = useFormField();
  return <SelectWithSearch {...props} triggerId={formItemId} ref={ref} />;
});

export const TinyFishSearchFormPartialSchema = {
  api_key: z.string().optional(),
  domain_type: z.string().optional(),
  location: z.string().optional(),
  language: z.string().optional(),
  top_n: z.coerce.number(),
};

const FormSchema = z.object({
  query: z.string(),
  ...TinyFishSearchFormPartialSchema,
});

export function TinyFishSearchWidgets() {
  const { t } = useTranslate('flow');
  const form = useFormContext();

  const domainTypeOptions = useMemo(
    () =>
      Object.values(TinyFishDomainType).map((x) => ({
        value: x,
        label: t(TinyFishDomainTypeLabelKeys[x]),
      })),
    [t],
  );

  return (
    <>
      <ApiKeyField placeholder={t('tinyFishApiKeyTip')} required></ApiKeyField>
      <FormField
        control={form.control}
        name={'domain_type'}
        render={({ field }) => (
          <FormItem>
            <FormLabel tooltip={t('tinyFishDomainTypeTip')}>
              {t('tinyFishDomainType')}
            </FormLabel>
            <FormControl>
              <LabeledSelect {...field} options={domainTypeOptions} />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      <RAGFlowFormItem
        name="location"
        label={t('tinyFishLocation')}
        tooltip={t('tinyFishLocationTip')}
      >
        <Input placeholder="US" />
      </RAGFlowFormItem>
      <RAGFlowFormItem
        name="language"
        label={t('tinyFishLanguage')}
        tooltip={t('tinyFishLanguageTip')}
      >
        <Input placeholder="en" />
      </RAGFlowFormItem>
      <TopNFormField max={10}></TopNFormField>
    </>
  );
}

// An imported DSL may omit top_n; the slider would then register 0, which the
// backend rejects, so fall back to the default the node is created with.
export function withTinyFishTopNDefault<T extends Record<string, any>>(
  values: T,
): T {
  if (values?.top_n !== undefined && values?.top_n !== null) {
    return values;
  }
  return { ...values, top_n: initialTinyFishSearchValues.top_n };
}

const TinyFishSearchOutputList = buildOutputList(
  initialTinyFishSearchValues.outputs,
);

function TinyFishSearchForm({ node }: INextOperatorForm) {
  const formValues = useFormValues(initialTinyFishSearchValues, node);
  const defaultValues = useMemo(
    () => withTinyFishTopNDefault(formValues),
    [formValues],
  );

  const form = useForm<z.infer<typeof FormSchema>>({
    defaultValues,
    resolver: zodResolver(FormSchema),
  });

  useWatchFormChange(node?.id, form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <QueryVariable></QueryVariable>
          <TinyFishSearchWidgets></TinyFishSearchWidgets>
        </FormContainer>
      </FormWrapper>
      <div className="p-5">
        <Output list={TinyFishSearchOutputList}></Output>
      </div>
    </Form>
  );
}

export default memo(TinyFishSearchForm);
