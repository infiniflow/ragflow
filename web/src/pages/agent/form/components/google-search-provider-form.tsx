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
  useMemo,
} from 'react';
import { useForm, useFormContext } from 'react-hook-form';
import { z } from 'zod';
import { SearchApiTimePeriod } from '../../constant';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { GoogleCountryOptions, GoogleLanguageOptions } from '../../options';
import { buildOutputList } from '../../utils/build-output-list';
import { withTopNDefault } from '../../utils/top-n-default';
import { useValues } from '../tool-form/use-values';
import { useWatchFormChange as useWatchToolFormChange } from '../tool-form/use-watch-change';
import { ApiKeyField } from './api-key-field';
import { FormWrapper } from './form-wrapper';
import { Output } from './output';
import { QueryVariable } from './query-variable';

export type GoogleSearchProviderFormConfig = {
  apiKeyTipKey: string;
  timePeriodLabelKey: string;
  timePeriodTipKey: string;
  timePeriodOptionKeys: Record<SearchApiTimePeriod, string>;
  initialValues: {
    top_n: number;
    outputs: Record<string, any>;
    [key: string]: any;
  };
  requireApiKey?: boolean;
};

const LabeledSelect = forwardRef<
  ComponentRef<typeof SelectWithSearch>,
  ComponentPropsWithoutRef<typeof SelectWithSearch>
>(function LabeledSelect(props, ref) {
  const { formItemId } = useFormField();
  return <SelectWithSearch {...props} triggerId={formItemId} ref={ref} />;
});

export function useGoogleSearchProviderPartialSchema(requireApiKey = false) {
  const { t } = useTranslate('flow');

  return useMemo(
    () => ({
      api_key: requireApiKey
        ? z
            .string()
            .refine((value) => value.trim().length > 0, t('apiKeyRequired'))
        : z.string().optional(),
      time_period: z.string().optional(),
      country: z.string().optional(),
      language: z.string().optional(),
      top_n: z.coerce.number(),
    }),
    [requireApiKey, t],
  );
}

export function GoogleSearchProviderWidgets({
  config,
}: {
  config: GoogleSearchProviderFormConfig;
}) {
  const { t } = useTranslate('flow');
  const form = useFormContext();

  const timePeriodOptions = useMemo(
    () =>
      Object.values(SearchApiTimePeriod).map((x) => ({
        value: x,
        label: t(config.timePeriodOptionKeys[x]),
      })),
    [config.timePeriodOptionKeys, t],
  );

  return (
    <>
      <ApiKeyField placeholder={t(config.apiKeyTipKey)} required></ApiKeyField>
      <FormField
        control={form.control}
        name={'time_period'}
        render={({ field }) => (
          <FormItem>
            <FormLabel tooltip={t(config.timePeriodTipKey)}>
              {t(config.timePeriodLabelKey)}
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

export function GoogleSearchProviderNodeForm({
  node,
  config,
}: INextOperatorForm & { config: GoogleSearchProviderFormConfig }) {
  const formValues = useFormValues(config.initialValues, node);
  const defaultValues = useMemo(
    () => withTopNDefault(formValues, config.initialValues.top_n),
    [config.initialValues.top_n, formValues],
  );
  const partialSchema = useGoogleSearchProviderPartialSchema(
    config.requireApiKey,
  );
  const FormSchema = useMemo(
    () => z.object({ query: z.string(), ...partialSchema }),
    [partialSchema],
  );
  const outputList = useMemo(
    () => buildOutputList(config.initialValues.outputs),
    [config.initialValues.outputs],
  );

  const form = useForm<z.infer<typeof FormSchema>>({
    defaultValues,
    resolver: zodResolver(FormSchema),
    mode: config.requireApiKey ? 'onChange' : undefined,
  });

  useWatchFormChange(node?.id, form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <QueryVariable></QueryVariable>
          <GoogleSearchProviderWidgets config={config} />
        </FormContainer>
      </FormWrapper>
      <div className="p-5">
        <Output list={outputList}></Output>
      </div>
    </Form>
  );
}

export function GoogleSearchProviderToolForm({
  config,
}: {
  config: GoogleSearchProviderFormConfig;
}) {
  const persistedValues = useValues();
  const values = useMemo(
    () => withTopNDefault(persistedValues, config.initialValues.top_n),
    [config.initialValues.top_n, persistedValues],
  );
  const partialSchema = useGoogleSearchProviderPartialSchema(
    config.requireApiKey,
  );
  const FormSchema = useMemo(() => z.object(partialSchema), [partialSchema]);

  const form = useForm<z.infer<typeof FormSchema>>({
    defaultValues: values,
    resolver: zodResolver(FormSchema),
    mode: config.requireApiKey ? 'onChange' : undefined,
  });

  useWatchToolFormChange(form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <GoogleSearchProviderWidgets config={config} />
        </FormContainer>
      </FormWrapper>
    </Form>
  );
}
