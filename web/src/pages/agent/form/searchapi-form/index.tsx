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
import { SelectWithSearch } from '@/components/originui/select-with-search';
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
import { SearchApiTimePeriod, initialSearchApiValues } from '../../constant';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { GoogleCountryOptions, GoogleLanguageOptions } from '../../options';
import { buildOutputList } from '../../utils/build-output-list';
import { ApiKeyField } from '../components/api-key-field';
import { FormWrapper } from '../components/form-wrapper';
import { Output } from '../components/output';
import { QueryVariable } from '../components/query-variable';

const SearchApiTimePeriodLabelKeys: Record<SearchApiTimePeriod, string> = {
  [SearchApiTimePeriod.Any]: 'searchApiTimePeriodAny',
  [SearchApiTimePeriod.LastHour]: 'searchApiTimePeriodHour',
  [SearchApiTimePeriod.LastDay]: 'searchApiTimePeriodDay',
  [SearchApiTimePeriod.LastWeek]: 'searchApiTimePeriodWeek',
  [SearchApiTimePeriod.LastMonth]: 'searchApiTimePeriodMonth',
  [SearchApiTimePeriod.LastYear]: 'searchApiTimePeriodYear',
};

const LabeledSelect = forwardRef<
  ComponentRef<typeof SelectWithSearch>,
  ComponentPropsWithoutRef<typeof SelectWithSearch>
>(function LabeledSelect(props, ref) {
  const { formItemId } = useFormField();
  return <SelectWithSearch {...props} triggerId={formItemId} ref={ref} />;
});

export const SearchApiFormPartialSchema = {
  api_key: z.string().optional(),
  time_period: z.string().optional(),
  country: z.string().optional(),
  language: z.string().optional(),
  top_n: z.coerce.number(),
};

const FormSchema = z.object({
  query: z.string(),
  ...SearchApiFormPartialSchema,
});

export function SearchApiWidgets() {
  const { t } = useTranslate('flow');
  const form = useFormContext();

  const timePeriodOptions = useMemo(
    () =>
      Object.values(SearchApiTimePeriod).map((x) => ({
        value: x,
        label: t(SearchApiTimePeriodLabelKeys[x]),
      })),
    [t],
  );

  return (
    <>
      <ApiKeyField placeholder={t('searchApiApiKeyTip')} required></ApiKeyField>
      <FormField
        control={form.control}
        name={'time_period'}
        render={({ field }) => (
          <FormItem>
            <FormLabel tooltip={t('searchApiTimePeriodTip')}>
              {t('searchApiTimePeriod')}
            </FormLabel>
            <FormControl>
              <LabeledSelect {...field} options={timePeriodOptions} />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      <FormField
        control={form.control}
        name={'country'}
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('country')}</FormLabel>
            <FormControl>
              <LabeledSelect {...field} options={GoogleCountryOptions} />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      <FormField
        control={form.control}
        name={'language'}
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('language')}</FormLabel>
            <FormControl>
              <LabeledSelect {...field} options={GoogleLanguageOptions} />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      <TopNFormField max={10}></TopNFormField>
    </>
  );
}

const SearchApiOutputList = buildOutputList(initialSearchApiValues.outputs);

function SearchApiForm({ node }: INextOperatorForm) {
  const defaultValues = useFormValues(initialSearchApiValues, node);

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
          <SearchApiWidgets></SearchApiWidgets>
        </FormContainer>
      </FormWrapper>
      <div className="p-5">
        <Output list={SearchApiOutputList}></Output>
      </div>
    </Form>
  );
}

export default memo(SearchApiForm);
