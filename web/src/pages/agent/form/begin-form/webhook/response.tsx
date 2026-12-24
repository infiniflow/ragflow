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
import { Textarea } from '@/components/ui/textarea';
import { WebHookResponseStatusFormField } from '@/components/webhook-response-status';
import { WebhookExecutionMode } from '@/pages/agent/constant';
import { buildOptions } from '@/utils/form';
import { useFormContext, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';

export function WebhookResponse() {
  const { t } = useTranslation();

  const form = useFormContext();

  const executionMode = useWatch({
    control: form.control,
    name: 'execution_mode',
  });

  return (
    <Collapse title={<div>Response</div>}>
      <section className="space-y-4">
        <RAGFlowFormItem
          name="execution_mode"
          label={t('flow.webhook.executionMode')}
          tooltip={t('flow.webhook.executionModeTip')}
        >
          <SelectWithSearch
            options={buildOptions(WebhookExecutionMode, t, 'flow.webhook')}
          ></SelectWithSearch>
        </RAGFlowFormItem>
        {executionMode === WebhookExecutionMode.Immediately && (
          <>
            <WebHookResponseStatusFormField
              name={'response.status'}
            ></WebHookResponseStatusFormField>
            <RAGFlowFormItem
              name="response.body_template"
              label={t('flow.webhook.bodyTemplate')}
            >
              <Textarea className="overflow-auto"></Textarea>
            </RAGFlowFormItem>
          </>
        )}
      </section>
    </Collapse>
  );
}
