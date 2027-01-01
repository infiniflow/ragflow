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
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { Form } from '@/components/ui/form';
import { Input } from '@/components/ui/input';
import { zodResolver } from '@hookform/resolvers/zod';
import { memo } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import { FormWrapper } from '../../components/form-wrapper';
import { useValues } from '../use-values';
import { useWatchFormChange } from '../use-watch-change';

export const OneCLIDefaultApiUrl = 'https://api.onecli.sh';

// The session token is saved as `api_key`, the field every tool uses for its
// secret, so the DSL export and the canvas checklist treat it as one.
export const FormSchema = z.object({
  api_key: z.string().trim().min(1),
  api_url: z
    .string()
    .trim()
    .refine(
      (value) => value === '' || /^https?:\/\/[^\s/?#@]+\/?$/i.test(value),
    )
    .optional(),
});

function OneCLIRequestForm() {
  const { t } = useTranslation();
  const values = useValues();

  const form = useForm<z.infer<typeof FormSchema>>({
    defaultValues: { api_key: '', api_url: '', ...values },
    resolver: zodResolver(FormSchema),
    mode: 'onChange',
  });

  useWatchFormChange(form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <RAGFlowFormItem
            name="api_key"
            label={t('flow.oneCLISessionToken')}
            tooltip={t('flow.oneCLISessionTokenTip')}
            required
          >
            <Input
              type="password"
              placeholder="oc_agent_..."
              autoComplete="off"
              aria-required
            ></Input>
          </RAGFlowFormItem>
          <RAGFlowFormItem
            name="api_url"
            label={t('flow.oneCLIApiUrl')}
            tooltip={t('flow.oneCLIApiUrlTip')}
          >
            <Input placeholder={OneCLIDefaultApiUrl}></Input>
          </RAGFlowFormItem>
        </FormContainer>
      </FormWrapper>
    </Form>
  );
}

export default memo(OneCLIRequestForm);
