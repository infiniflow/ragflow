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
import { Form } from '@/components/ui/form';
import { useTranslate } from '@/hooks/common-hooks';
import { useMemo } from 'react';
import { z } from 'zod';
import { SearchApiTimePeriod } from '../../constant';
import { INextOperatorForm } from '../../interface';
import { GoogleCountryOptions, GoogleLanguageOptions } from '../../options';
import { useStandardToolForm } from '../tool-form/use-tool-form';
import { ApiKeyField } from './api-key-field';
import { FormWrapper } from './form-wrapper';
import { SelectFormField } from './labeled-select';
import {
  type StandardSearchInitialValues,
  StandardSearchNodeForm,
} from './standard-search-node-form';

export type GoogleSearchProviderFormConfig = {
  apiKeyTipKey: string;
  timePeriodLabelKey: string;
  timePeriodTipKey: string;
  timePeriodOptionKeys: Record<SearchApiTimePeriod, string>;
  initialValues: StandardSearchInitialValues;
  requireApiKey?: boolean;
};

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
      <SelectFormField
        name="time_period"
        label={t(config.timePeriodLabelKey)}
        tooltip={t(config.timePeriodTipKey)}
        options={timePeriodOptions}
      />
      <SelectFormField
        name="country"
        label={t('country')}
        options={GoogleCountryOptions}
      />
      <SelectFormField
        name="language"
        label={t('language')}
        options={GoogleLanguageOptions}
      />
      <TopNFormField max={10}></TopNFormField>
    </>
  );
}

export function GoogleSearchProviderNodeForm({
  node,
  config,
}: INextOperatorForm & { config: GoogleSearchProviderFormConfig }) {
  const partialSchema = useGoogleSearchProviderPartialSchema(
    config.requireApiKey,
  );

  return (
    <StandardSearchNodeForm
      node={node}
      initialValues={config.initialValues}
      partialSchema={partialSchema}
      validateOnChange={config.requireApiKey}
    >
      <GoogleSearchProviderWidgets config={config} />
    </StandardSearchNodeForm>
  );
}

export function GoogleSearchProviderToolForm({
  config,
}: {
  config: GoogleSearchProviderFormConfig;
}) {
  const partialSchema = useGoogleSearchProviderPartialSchema(
    config.requireApiKey,
  );
  const form = useStandardToolForm({
    partialSchema,
    defaultTopN: config.initialValues.top_n,
    validateOnChange: config.requireApiKey,
  });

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
