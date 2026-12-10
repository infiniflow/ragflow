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
