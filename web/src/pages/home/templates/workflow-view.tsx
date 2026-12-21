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

import { CreateAgentDialog } from '@/components/agent-creation/create-agent-dialog';
import { useWorkflowTemplateCreator } from '@/components/agent-creation/hooks/use-workflow-template-creator';
import { WorkflowTemplateCard } from '@/components/template-card';
import { AgentCategory, FlowType } from '@/constants/agent';
import { useFetchAgentTemplates } from '@/hooks/use-agent-request';
import { resolveTemplateLanguage } from '@/utils/agent-template';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { TemplateGrid } from './template-grid';

export function WorkflowView() {
  const { i18n } = useTranslation();
  const { data: templates, loading } = useFetchAgentTemplates();
  const language = resolveTemplateLanguage(i18n.language);
  const {
    creatingVisible,
    creatingLoading,
    selectedTemplate,
    showCreateDialog,
    hideCreatingModal,
    handleCreate,
  } = useWorkflowTemplateCreator();

  const workflowTemplates = useMemo(
    () =>
      templates.filter(
        (template) =>
          !template.canvas_category ||
          template.canvas_category === AgentCategory.AgentCanvas,
      ),
    [templates],
  );

  return (
    <>
      <TemplateGrid loading={loading} isEmpty={workflowTemplates.length === 0}>
        {workflowTemplates.map((template) => (
          <WorkflowTemplateCard
            key={template.id}
            template={template}
            language={language}
            onUse={showCreateDialog}
          />
        ))}
      </TemplateGrid>

      {creatingVisible && (
        <CreateAgentDialog
          loading={creatingLoading}
          visible={creatingVisible}
          hideModal={hideCreatingModal}
          selectedType={FlowType.Agent}
          template={selectedTemplate}
          onOk={handleCreate}
        />
      )}
    </>
  );
}
