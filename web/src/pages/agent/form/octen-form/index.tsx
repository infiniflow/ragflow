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
import { OctenTimeRange, initialOctenSearchValues } from '../../constant';
import { INextOperatorForm } from '../../interface';
import { withTopNDefault } from '../../utils/top-n-default';
import { ApiKeyField } from '../components/api-key-field';
import { requiredApiKeySchema } from '../components/api-key-schema';
import { SelectFormField } from '../components/labeled-select';
import { StandardSearchNodeForm } from '../components/standard-search-node-form';

const OctenTimeRangeLabelKeys: Record<OctenTimeRange, string> = {
  [OctenTimeRange.Any]: 'octenTimeRangeAny',
  [OctenTimeRange.Day]: 'octenTimeRangeDay',
  [OctenTimeRange.Week]: 'octenTimeRangeWeek',
  [OctenTimeRange.Month]: 'octenTimeRangeMonth',
  [OctenTimeRange.Year]: 'octenTimeRangeYear',
};

export function useOctenFormPartialSchema() {
  const { t } = useTranslate('flow');

  return useMemo(
    () => ({
      api_key: requiredApiKeySchema(t('apiKeyRequired')),
      time_range: z.string().optional(),
      top_n: z.coerce.number(),
    }),
    [t],
  );
}

// An imported DSL may omit top_n; the slider would then register 0, which the
// backend rejects, so fall back to the default the node is created with.
export function withOctenTopNDefault<T extends Record<string, any>>(
  values: T,
): T {
  return withTopNDefault(values, initialOctenSearchValues.top_n);
}

export function OctenWidgets() {
  const { t } = useTranslate('flow');

  const timeRangeOptions = useMemo(
    () =>
      Object.values(OctenTimeRange).map((x) => ({
        value: x,
        label: t(OctenTimeRangeLabelKeys[x]),
      })),
    [t],
  );

  return (
    <>
      <ApiKeyField placeholder={t('octenApiKeyTip')} required></ApiKeyField>
      <SelectFormField
        name="time_range"
        label={t('octenTimeRange')}
        tooltip={t('octenTimeRangeTip')}
        options={timeRangeOptions}
      />
      <TopNFormField max={20}></TopNFormField>
    </>
  );
}

function OctenForm({ node }: INextOperatorForm) {
  const partialSchema = useOctenFormPartialSchema();

  return (
    <StandardSearchNodeForm
      node={node}
      initialValues={initialOctenSearchValues}
      partialSchema={partialSchema}
      validateOnChange
    >
      <OctenWidgets></OctenWidgets>
    </StandardSearchNodeForm>
  );
}

export default memo(OctenForm);
