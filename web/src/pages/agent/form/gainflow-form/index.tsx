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

import { TopNFormField } from '@/components/top-n-item';
import { useTranslate } from '@/hooks/common-hooks';
import { memo, useMemo } from 'react';
import { z } from 'zod';
import { GainflowFreshness, initialGainflowSearchValues } from '../../constant';
import { INextOperatorForm } from '../../interface';
import { withTopNDefault } from '../../utils/top-n-default';
import { ApiKeyField } from '../components/api-key-field';
import { requiredApiKeySchema } from '../components/api-key-schema';
import { SelectFormField } from '../components/labeled-select';
import { StandardSearchNodeForm } from '../components/standard-search-node-form';

const GainflowFreshnessLabelKeys: Record<GainflowFreshness, string> = {
  [GainflowFreshness.Any]: 'gainflowFreshnessAny',
  [GainflowFreshness.Day]: 'gainflowFreshnessDay',
  [GainflowFreshness.Week]: 'gainflowFreshnessWeek',
  [GainflowFreshness.Month]: 'gainflowFreshnessMonth',
  [GainflowFreshness.Year]: 'gainflowFreshnessYear',
};

export function useGainflowFormPartialSchema() {
  const { t } = useTranslate('flow');

  return useMemo(
    () => ({
      api_key: requiredApiKeySchema(t('apiKeyRequired')),
      freshness: z.string().optional(),
      top_n: z.coerce.number(),
    }),
    [t],
  );
}

// An imported DSL may omit top_n; the slider would then register 0, which the
// backend rejects, so fall back to the default the node is created with.
export function withGainflowTopNDefault<T extends Record<string, any>>(
  values: T,
): T {
  return withTopNDefault(values, initialGainflowSearchValues.top_n);
}

export function GainflowWidgets() {
  const { t } = useTranslate('flow');

  const freshnessOptions = useMemo(
    () =>
      Object.values(GainflowFreshness).map((x) => ({
        value: x,
        label: t(GainflowFreshnessLabelKeys[x]),
      })),
    [t],
  );

  return (
    <>
      <ApiKeyField placeholder={t('gainflowApiKeyTip')} required></ApiKeyField>
      <SelectFormField
        name="freshness"
        label={t('gainflowFreshness')}
        tooltip={t('gainflowFreshnessTip')}
        options={freshnessOptions}
      />
      <TopNFormField max={10}></TopNFormField>
    </>
  );
}

function GainflowForm({ node }: INextOperatorForm) {
  const partialSchema = useGainflowFormPartialSchema();

  return (
    <StandardSearchNodeForm
      node={node}
      initialValues={initialGainflowSearchValues}
      partialSchema={partialSchema}
      validateOnChange
    >
      <GainflowWidgets></GainflowWidgets>
    </StandardSearchNodeForm>
  );
}

export default memo(GainflowForm);
