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
import { SettingsFormLayout } from '@/components/settings-form-layout';
import { Button } from '@/components/ui/button';
import { Form } from '@/components/ui/form';
import { CompilationTemplateKind } from '@/constants/compilation';
import { ICompilationTemplateBuiltin } from '@/interfaces/database/compilation-template';
import { FormEvent, useCallback, useMemo, useState } from 'react';
import { useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';

import { BlueprintSection } from './components/blueprint-section';
import { CompilationTemplateEditorSidebar } from './sidebar';
import { JsonPreview } from './components/json-preview';
import { TemplateConfiguration } from './components/template-configuration';
import { CompilationTemplateEditorView } from './constant';
import { CompilationTemplateGroupSaveResult } from './hooks/use-compilation-template-group-submit';
import { useEditNextCompilationTemplateGroup } from './hooks/use-edit-next-compilation-template-group';

const SelectedTemplateIndex = 0;

type CompilationTemplateGroupEditorProps = {
  id?: string;
  lockedTemplate?: ICompilationTemplateBuiltin;
  onSuccess: (result: CompilationTemplateGroupSaveResult) => void;
  onCancel: () => void;
  cancelText: string;
  sidebarCollapsed?: boolean;
  onSidebarCollapse?: () => void;
};

// Shared body of the edit-next route page and the create dialog: secondary
// navigation, configuration/JSON content, and the cancel/save footer. The
// parent must give it a bounded-height flex column to fill.
export function CompilationTemplateGroupEditor({
  id,
  lockedTemplate,
  onSuccess,
  onCancel,
  cancelText,
  sidebarCollapsed = false,
  onSidebarCollapse,
}: CompilationTemplateGroupEditorProps) {
  const { t } = useTranslation();
  const { form, kindOptions, builtins, onSubmit, isLoading } =
    useEditNextCompilationTemplateGroup({
      id,
      lockedTemplate,
      onSuccess,
    });
  const [activeView, setActiveView] = useState(
    CompilationTemplateEditorView.Configuration,
  );

  const selectedKind = useWatch({
    control: form.control,
    name: `templates.${SelectedTemplateIndex}.kind`,
  });
  const templateName = useWatch({
    control: form.control,
    name: `templates.${SelectedTemplateIndex}.name`,
  });
  const allFormValues = useWatch({ control: form.control });

  const isArtifacts = selectedKind === CompilationTemplateKind.Artifacts;

  const handleSave = useMemo(
    () => form.handleSubmit(onSubmit),
    [form, onSubmit],
  );

  const handleSubmit = useCallback(
    (event: FormEvent<HTMLFormElement>) => {
      event.stopPropagation();
      handleSave(event);
    },
    [handleSave],
  );

  return (
    <Form {...form}>
      <form className="flex-1 min-h-0 flex flex-col" onSubmit={handleSubmit}>
        <div className="flex min-h-0 flex-1">
          {!sidebarCollapsed && (
            <CompilationTemplateEditorSidebar
              activeView={activeView}
              templateName={templateName}
              onViewChange={setActiveView}
              onCollapse={onSidebarCollapse}
            />
          )}

          <section className="min-h-0 min-w-0 flex-1 pt-3">
            <PageFrame>
              <SettingsFormLayout
                actions={
                  <>
                    <Button type="button" variant="outline" onClick={onCancel}>
                      {cancelText}
                    </Button>
                    <Button type="submit" loading={isLoading}>
                      {t('common.save')}
                    </Button>
                  </>
                }
              >
                {activeView === CompilationTemplateEditorView.Json ? (
                  <JsonPreview value={allFormValues} />
                ) : (
                  <TemplateConfiguration
                    form={form}
                    builtins={builtins}
                    kindOptions={kindOptions}
                    selectedTemplateIndex={SelectedTemplateIndex}
                    templateSelectionDisabled={Boolean(lockedTemplate)}
                  >
                    {isArtifacts && (
                      <BlueprintSection
                        form={form}
                        selectedTemplateIndex={SelectedTemplateIndex}
                        builtins={builtins}
                      />
                    )}
                  </TemplateConfiguration>
                )}
              </SettingsFormLayout>
            </PageFrame>
          </section>
        </div>
      </form>
    </Form>
  );
}
