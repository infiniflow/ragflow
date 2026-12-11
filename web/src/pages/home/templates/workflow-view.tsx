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
