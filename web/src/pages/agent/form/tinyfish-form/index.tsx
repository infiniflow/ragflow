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
import {
  TinyFishDomainType,
  initialTinyFishSearchValues,
} from '../../constant';
import { INextOperatorForm } from '../../interface';
import { withTopNDefault } from '../../utils/top-n-default';
import { ApiKeyField } from '../components/api-key-field';
import { SelectFormField } from '../components/labeled-select';
import { StandardSearchNodeForm } from '../components/standard-search-node-form';

const TinyFishDomainTypeLabelKeys: Record<TinyFishDomainType, string> = {
  [TinyFishDomainType.Web]: 'tinyFishDomainTypeWeb',
  [TinyFishDomainType.News]: 'tinyFishDomainTypeNews',
  [TinyFishDomainType.ResearchPaper]: 'tinyFishDomainTypeResearchPaper',
};

export const TinyFishSearchFormPartialSchema = {
  api_key: z.string().optional(),
  domain_type: z.string().optional(),
  location: z.string().optional(),
  language: z.string().optional(),
  top_n: z.coerce.number(),
};

export function TinyFishSearchWidgets() {
  const { t } = useTranslate('flow');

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
      <SelectFormField
        name="domain_type"
        label={t('tinyFishDomainType')}
        tooltip={t('tinyFishDomainTypeTip')}
        options={domainTypeOptions}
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
  return withTopNDefault(values, initialTinyFishSearchValues.top_n);
}

function TinyFishSearchForm({ node }: INextOperatorForm) {
  return (
    <StandardSearchNodeForm
      node={node}
      initialValues={initialTinyFishSearchValues}
      partialSchema={TinyFishSearchFormPartialSchema}
    >
      <TinyFishSearchWidgets></TinyFishSearchWidgets>
    </StandardSearchNodeForm>
  );
}

export default memo(TinyFishSearchForm);
