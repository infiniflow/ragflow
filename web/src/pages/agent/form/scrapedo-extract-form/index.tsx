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
import { Switch } from '@/components/ui/switch';
import { useTranslate } from '@/hooks/common-hooks';
import { memo, useMemo } from 'react';
import { z } from 'zod';
import { initialScrapeDoExtractValues } from '../../constant';
import { INextOperatorForm } from '../../interface';
import { ApiKeyField } from '../components/api-key-field';
import { requiredApiKeySchema } from '../components/api-key-schema';
import { UrlExtractForm } from '../components/url-extract-form';

const ScrapeDoSwitches = [
  { name: 'render', label: 'scrapeDoRender', tooltip: 'scrapeDoRenderTip' },
  { name: 'super', label: 'scrapeDoSuper', tooltip: 'scrapeDoSuperTip' },
];

export function useScrapeDoFormPartialSchema() {
  const { t } = useTranslate('flow');

  return useMemo(
    () => ({
      api_key: requiredApiKeySchema(t('apiKeyRequired')),
      render: z.boolean().optional(),
      super: z.boolean().optional(),
    }),
    [t],
  );
}

export function ScrapeDoWidgets() {
  const { t } = useTranslate('flow');

  return (
    <>
      <ApiKeyField placeholder={t('scrapeDoApiKeyTip')} required></ApiKeyField>
      {ScrapeDoSwitches.map(({ name, label, tooltip }) => (
        <RAGFlowFormItem
          key={name}
          name={name}
          label={t(label)}
          tooltip={t(tooltip)}
          horizontal={true}
          labelClassName="w-full"
          valueClassName="w-8"
        >
          {(field) => (
            <Switch
              aria-label={t(label)}
              checked={field.value ?? false}
              onCheckedChange={field.onChange}
            />
          )}
        </RAGFlowFormItem>
      ))}
    </>
  );
}

function ScrapeDoExtractForm({ node }: INextOperatorForm) {
  const partialSchema = useScrapeDoFormPartialSchema();

  return (
    <UrlExtractForm
      node={node}
      initialValues={initialScrapeDoExtractValues}
      partialSchema={partialSchema}
      urlLabelKey="scrapeDoExtractUrl"
    >
      <ScrapeDoWidgets></ScrapeDoWidgets>
    </UrlExtractForm>
  );
}

export default memo(ScrapeDoExtractForm);
