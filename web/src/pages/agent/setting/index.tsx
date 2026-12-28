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

import { PageFrame } from '@/components/page-frame';
import { SettingsFormContainer } from '@/components/settings-form-container';
import { ButtonLoading } from '@/components/ui/button';
import { useFetchAgent, useSaveAgent } from '@/hooks/use-agent-request';
import { useCanManageAgent } from '@/ee/pages/agent/can-edit-agent';
import { useCallback } from 'react';
import { useTranslation } from 'react-i18next';
import {
  AgentSettingId,
  SettingForm,
  SettingFormSchemaType,
} from './setting-form';

export default function AgentSetting() {
  const { t } = useTranslation();
  const { saveAgent, loading } = useSaveAgent();
  const { data: agent } = useFetchAgent();
  const canManage = useCanManageAgent(
    agent.operator_permission ?? 0,
    agent.tenant_id,
  );
  const readOnly = !canManage;

  const submit = useCallback(
    async (values: SettingFormSchemaType) => {
      if (!canManage) return;
      await saveAgent(values);
    },
    [canManage, saveAgent],
  );

  return (
    <PageFrame className="overflow-y-auto">
      <SettingsFormContainer className="p-5">
        <header className="pb-8">
          <h1 className="text-xl font-semibold text-text-primary">
            {t('flow.setting')}
          </h1>
        </header>
        <SettingForm submit={submit} readOnly={readOnly} />
        {!readOnly && (
          <footer className="mt-8 flex justify-end">
            <ButtonLoading
              type="submit"
              form={AgentSettingId}
              loading={loading}
            >
              {t('common.save')}
            </ButtonLoading>
          </footer>
        )}
      </SettingsFormContainer>
    </PageFrame>
  );
}
