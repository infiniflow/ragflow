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

import { RAGFlowFormItem } from '@/components/ragflow-form';
import { TopNFormField } from '@/components/top-n-item';
import { Input } from '@/components/ui/input';
import { useTranslate } from '@/hooks/common-hooks';
import { memo, useMemo } from 'react';
import { z } from 'zod';
import { initialAutomatioSearchValues } from '../../constant';
import { INextOperatorForm } from '../../interface';
import { ApiKeyField } from '../components/api-key-field';
import { requiredApiKeySchema } from '../components/api-key-schema';
import { StandardSearchNodeForm } from '../components/standard-search-node-form';

export function useAutomatioFormPartialSchema() {
  const { t } = useTranslate('flow');

  return useMemo(
    () => ({
      api_key: requiredApiKeySchema(t('apiKeyRequired')),
      country: z.string().optional(),
      language: z.string().optional(),
      top_n: z.coerce.number(),
    }),
    [t],
  );
}

export function AutomatioWidgets() {
  const { t } = useTranslate('flow');

  return (
    <>
      <ApiKeyField placeholder={t('automatioApiKeyTip')} required></ApiKeyField>
      <RAGFlowFormItem
        name="country"
        label={t('country')}
        tooltip={t('automatioCountryTip')}
      >
        <Input placeholder="us" />
      </RAGFlowFormItem>
      <RAGFlowFormItem
        name="language"
        label={t('language')}
        tooltip={t('automatioLanguageTip')}
      >
        <Input placeholder="en" />
      </RAGFlowFormItem>
      <TopNFormField max={10}></TopNFormField>
    </>
  );
}

function AutomatioForm({ node }: INextOperatorForm) {
  const partialSchema = useAutomatioFormPartialSchema();

  return (
    <StandardSearchNodeForm
      node={node}
      initialValues={initialAutomatioSearchValues}
      partialSchema={partialSchema}
      validateOnChange
    >
      <AutomatioWidgets></AutomatioWidgets>
    </StandardSearchNodeForm>
  );
}

export default memo(AutomatioForm);
