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
import { SerpWizTimePeriod, initialSerpWizSearchValues } from '../../constant';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { GoogleCountryOptions, GoogleLanguageOptions } from '../../options';
import { buildOutputList } from '../../utils/build-output-list';
import { withTopNDefault } from '../../utils/top-n-default';
import { ApiKeyField } from '../components/api-key-field';
import { FormWrapper } from '../components/form-wrapper';
import { Output } from '../components/output';
import { QueryVariable } from '../components/query-variable';

const SerpWizTimePeriodLabelKeys: Record<SerpWizTimePeriod, string> = {
  [SerpWizTimePeriod.Any]: 'serpWizTimePeriodAny',
  [SerpWizTimePeriod.LastHour]: 'serpWizTimePeriodHour',
  [SerpWizTimePeriod.LastDay]: 'serpWizTimePeriodDay',
  [SerpWizTimePeriod.LastWeek]: 'serpWizTimePeriodWeek',
  [SerpWizTimePeriod.LastMonth]: 'serpWizTimePeriodMonth',
  [SerpWizTimePeriod.LastYear]: 'serpWizTimePeriodYear',
};

const LabeledSelect = forwardRef<
  ComponentRef<typeof SelectWithSearch>,
  ComponentPropsWithoutRef<typeof SelectWithSearch>
>(function LabeledSelect(props, ref) {
  const { formItemId } = useFormField();
  return <SelectWithSearch {...props} triggerId={formItemId} ref={ref} />;
});

export function useSerpWizFormPartialSchema() {
  const { t } = useTranslate('flow');

  return useMemo(
    () => ({
      api_key: z
        .string()
        .refine((value) => value.trim().length > 0, t('apiKeyRequired')),
      time_period: z.string().optional(),
      country: z.string().optional(),
      language: z.string().optional(),
      top_n: z.coerce.number(),
    }),
    [t],
  );
}

// An imported DSL may omit top_n; the slider would then register 0, which the
// backend rejects, so fall back to the default the node is created with.
export function withSerpWizTopNDefault<T extends Record<string, any>>(
  values: T,
): T {
  return withTopNDefault(values, initialSerpWizSearchValues.top_n);
}

export function SerpWizWidgets() {
  const { t } = useTranslate('flow');
  const form = useFormContext();

  const timePeriodOptions = useMemo(
    () =>
      Object.values(SerpWizTimePeriod).map((x) => ({
        value: x,
        label: t(SerpWizTimePeriodLabelKeys[x]),
      })),
    [t],
  );

  return (
    <>
      <ApiKeyField placeholder={t('serpWizApiKeyTip')} required></ApiKeyField>
      <FormField
        control={form.control}
        name={'time_period'}
        render={({ field }) => (
          <FormItem>
            <FormLabel tooltip={t('serpWizTimePeriodTip')}>
              {t('serpWizTimePeriod')}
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

const SerpWizOutputList = buildOutputList(initialSerpWizSearchValues.outputs);

function SerpWizForm({ node }: INextOperatorForm) {
  const formValues = useFormValues(initialSerpWizSearchValues, node);
  const defaultValues = useMemo(
    () => withSerpWizTopNDefault(formValues),
    [formValues],
  );
  const partialSchema = useSerpWizFormPartialSchema();
  const FormSchema = useMemo(
    () => z.object({ query: z.string(), ...partialSchema }),
    [partialSchema],
  );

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
          <QueryVariable></QueryVariable>
          <SerpWizWidgets></SerpWizWidgets>
        </FormContainer>
      </FormWrapper>
      <div className="p-5">
        <Output list={SerpWizOutputList}></Output>
      </div>
    </Form>
  );
}

export default memo(SerpWizForm);
