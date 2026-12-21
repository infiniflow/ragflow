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

import { Collapse } from '@/components/collapse';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import {
  WebhookContentType,
  WebhookRequestParameters,
} from '@/pages/agent/constant';
import { buildOptions } from '@/utils/form';
import { useMemo } from 'react';
import { useFormContext, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { DynamicRequest } from './dynamic-request';

// Dots are path separators; other HTTP token punctuation is not supported by variable references.
const HeaderNameInvalidCharacters = /[^0-9a-zA-Z_-]/g;

/** Configures request fields with header names supported by downstream variable references. */
export function WebhookRequestSchema() {
  const { t } = useTranslation();
  const form = useFormContext();
  const contentType = useWatch({
    name: 'content_types',
    control: form.control,
  });
  const isFormDataContentType =
    contentType === WebhookContentType.MultipartFormData;

  const bodyOperatorList = useMemo(() => {
    return isFormDataContentType
      ? [
          WebhookRequestParameters.String,
          WebhookRequestParameters.Number,
          WebhookRequestParameters.Boolean,
          WebhookRequestParameters.File,
        ]
      : [
          WebhookRequestParameters.String,
          WebhookRequestParameters.Number,
          WebhookRequestParameters.Boolean,
          WebhookRequestParameters.Object,
        ];
  }, [isFormDataContentType]);

  return (
    <Collapse title={<div>{t('flow.webhook.schema')}</div>}>
      <section className="space-y-4">
        <RAGFlowFormItem
          name="content_types"
          label={t('flow.webhook.contentTypes')}
        >
          <SelectWithSearch
            options={buildOptions(WebhookContentType)}
          ></SelectWithSearch>
        </RAGFlowFormItem>
        <DynamicRequest
          name="schema.query"
          label={t('flow.webhook.queryParameters')}
          operatorList={[
            WebhookRequestParameters.String,
            WebhookRequestParameters.Number,
            WebhookRequestParameters.Boolean,
          ]}
        ></DynamicRequest>
        <DynamicRequest
          name="schema.headers"
          keyInputPattern={HeaderNameInvalidCharacters}
          label={t('flow.webhook.headerParameters')}
          operatorList={[WebhookRequestParameters.String]}
        ></DynamicRequest>
        <DynamicRequest
          name="schema.body"
          operatorList={bodyOperatorList}
          label={t('flow.webhook.requestBodyParameters')}
        ></DynamicRequest>
      </section>
    </Collapse>
  );
}
