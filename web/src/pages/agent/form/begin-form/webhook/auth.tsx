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

import { SelectWithSearch } from '@/components/originui/select-with-search';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { Input } from '@/components/ui/input';
import { Switch } from '@/components/ui/switch';
import { WebhookJWTAlgorithmList } from '@/constants/agent';
import { WebhookSecurityAuthType } from '@/pages/agent/constant';
import { buildOptions } from '@/utils/form';
import { useCallback } from 'react';
import { useFormContext, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { DynamicStringForm } from '../../components/dynamic-string-form';

const AlgorithmOptions = buildOptions(WebhookJWTAlgorithmList);

export function Auth() {
  const { t } = useTranslation();
  const form = useFormContext();

  const authType = useWatch({
    name: 'security.auth_type',
    control: form.control,
  });

  const renderTokenAuth = useCallback(
    () => (
      <>
        <RAGFlowFormItem
          name="security.token.token_header"
          label={t('flow.webhook.tokenHeader')}
        >
          <Input></Input>
        </RAGFlowFormItem>
        <RAGFlowFormItem
          name="security.token.token_value"
          label={t('flow.webhook.tokenValue')}
        >
          <Input></Input>
        </RAGFlowFormItem>
      </>
    ),
    [t],
  );

  const renderBasicAuth = useCallback(
    () => (
      <>
        <RAGFlowFormItem
          name="security.basic_auth.username"
          label={t('flow.webhook.username')}
        >
          <Input></Input>
        </RAGFlowFormItem>
        <RAGFlowFormItem
          name="security.basic_auth.password"
          label={t('flow.webhook.password')}
        >
          <Input type="password" autoComplete="new-password"></Input>
        </RAGFlowFormItem>
      </>
    ),
    [t],
  );

  const renderJwtAuth = useCallback(
    () => (
      <>
        <RAGFlowFormItem
          name="security.jwt.algorithm"
          label={t('flow.webhook.algorithm')}
        >
          <SelectWithSearch options={AlgorithmOptions}></SelectWithSearch>
        </RAGFlowFormItem>
        <RAGFlowFormItem
          name="security.jwt.secret"
          label={t('flow.webhook.secret')}
        >
          <Input></Input>
        </RAGFlowFormItem>
        <RAGFlowFormItem
          name="security.jwt.issuer"
          label={t('flow.webhook.issuer')}
        >
          <Input></Input>
        </RAGFlowFormItem>
        <RAGFlowFormItem
          name="security.jwt.audience"
          label={t('flow.webhook.audience')}
        >
          <Input></Input>
        </RAGFlowFormItem>
        <DynamicStringForm
          name="security.jwt.required_claims"
          label={t('flow.webhook.requiredClaims')}
        ></DynamicStringForm>
      </>
    ),
    [t],
  );

  const AuthMap = {
    [WebhookSecurityAuthType.Token]: renderTokenAuth,
    [WebhookSecurityAuthType.Basic]: renderBasicAuth,
    [WebhookSecurityAuthType.Jwt]: renderJwtAuth,
    [WebhookSecurityAuthType.None]: () => (
      <RAGFlowFormItem
        name="security.allow_anonymous"
        label={t('flow.webhook.allowAnonymous')}
        tooltip={t('flow.webhook.allowAnonymousTip')}
        horizontal
      >
        {(field) => (
          <Switch
            checked={field.value}
            onCheckedChange={field.onChange}
          ></Switch>
        )}
      </RAGFlowFormItem>
    ),
  };

  return (
    <div key={`auth-${authType}`} className="space-y-5">
      {AuthMap[
        (authType ?? WebhookSecurityAuthType.None) as WebhookSecurityAuthType
      ]()}
    </div>
  );
}
