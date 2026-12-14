import { CreateCompilationTemplateGroupDialog } from '@/components/create-compilation-template-group-dialog';
import { TemplateCard } from '@/components/template-card';
import { TemplateCardLayout } from '@/constants/template-card';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import { useFetchBuiltinCompilationTemplates } from '@/hooks/use-compilation-template-request';
import {
  ICompilationTemplateBuiltin,
  ICompilationTemplateGroup,
} from '@/interfaces/database/compilation-template';
import { useCallback, useState } from 'react';
import { TemplateGrid } from './template-grid';

function CompilationTemplateCard({
  template,
  onUse,
}: {
  template: ICompilationTemplateBuiltin;
  onUse: (template: ICompilationTemplateBuiltin) => void;
}) {
  const handleUse = useCallback(() => {
    onUse(template);
  }, [onUse, template]);

  return (
    <TemplateCard
      name={template.display_name}
      description={template.description}
      onUse={handleUse}
      layout={TemplateCardLayout.FooterAction}
    />
  );
}

export function CompilationView() {
  const { data, loading } = useFetchBuiltinCompilationTemplates();
  const { navigateToCompilationEditor } = useNavigatePage();
  const [selectedTemplate, setSelectedTemplate] =
    useState<ICompilationTemplateBuiltin>();
  const templates = data;

  const showCreateDialog = useCallback(
    (template: ICompilationTemplateBuiltin) => {
      setSelectedTemplate(template);
    },
    [],
  );

  const hideCreateDialog = useCallback(() => {
    setSelectedTemplate(undefined);
  }, []);

  const handleOpenChange = useCallback(
    (open: boolean) => {
      if (!open) {
        hideCreateDialog();
      }
    },
    [hideCreateDialog],
  );

  const handleCreated = useCallback(
    (group: ICompilationTemplateGroup) => {
      hideCreateDialog();
      navigateToCompilationEditor(group.id);
    },
    [hideCreateDialog, navigateToCompilationEditor],
  );

  return (
    <>
      <TemplateGrid loading={loading} isEmpty={templates.length === 0}>
        {templates.map((template) => (
          <CompilationTemplateCard
            key={template.id}
            template={template}
            onUse={showCreateDialog}
          />
        ))}
      </TemplateGrid>

      {selectedTemplate && (
        <CreateCompilationTemplateGroupDialog
          key={selectedTemplate.id}
          open
          onOpenChange={handleOpenChange}
          onCreated={handleCreated}
          lockedTemplate={selectedTemplate}
        />
      )}
    </>
  );
}
