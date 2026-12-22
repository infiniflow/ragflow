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
import { TruncatedText } from '@/components/truncated-text';
import { Button } from '@/components/ui/button';
import { Form } from '@/components/ui/form';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { CompilationTemplateKind } from '@/constants/compilation';
import { ICompilationTemplateBuiltin } from '@/interfaces/database/compilation-template';
import { formatKindLabel } from '@/utils/compilation-template-util';
import { TFunction } from 'i18next';
import { Plus, Trash2 } from 'lucide-react';
import { FormEvent, useCallback, useMemo, useState } from 'react';
import { useFieldArray, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';

import { BlueprintSection } from './components/blueprint-section';
import { CompilationTemplateEditorSidebar } from './sidebar';
import { JsonPreview } from './components/json-preview';
import { TemplateConfiguration } from './components/template-configuration';
import {
  CompilationTemplateEditorView,
  createDefaultTemplate,
} from './constant';
import { getAvailableKindOptions } from './hooks/use-available-kind-options';
import { CompilationTemplateGroupSaveResult } from './hooks/use-compilation-template-group-submit';
import { useEditNextCompilationTemplateGroup } from './hooks/use-edit-next-compilation-template-group';
import { TemplateSchemaType } from './schema';

const getTemplateLabel = (
  t: TFunction,
  template: TemplateSchemaType | undefined,
  index: number,
) => {
  const name = template?.name?.trim();
  if (name) return name;
  if (template?.kind) return formatKindLabel(t, template.kind);
  return t('knowledgeCompilation.templateFallback', { index: index + 1 });
};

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
  const [selectedTemplateIndex, setSelectedTemplateIndex] = useState(0);

  const { fields, append, remove } = useFieldArray({
    control: form.control,
    name: 'templates',
    keyName: 'fieldKey',
  });
  const allFormValues = useWatch({ control: form.control });
  const templates = useMemo(
    () => (allFormValues?.templates ?? []) as TemplateSchemaType[],
    [allFormValues?.templates],
  );
  const activeTemplateIndex = Math.min(
    selectedTemplateIndex,
    Math.max(templates.length - 1, 0),
  );

  const activeTemplate = templates[activeTemplateIndex];
  const isArtifacts =
    activeTemplate?.kind === CompilationTemplateKind.Artifacts;
  const templateSelectionDisabled = Boolean(lockedTemplate);
  const canAddTemplate =
    !templateSelectionDisabled &&
    getAvailableKindOptions(templates, kindOptions).length > 0;

  const handleSelectTemplate = useCallback((value: string) => {
    const index = Number(value);
    if (Number.isInteger(index) && index >= 0) {
      setSelectedTemplateIndex(index);
    }
  }, []);

  const handleAddTemplate = useCallback(() => {
    if (!canAddTemplate) return;
    const nextIndex = (form.getValues('templates') ?? []).length;
    append(createDefaultTemplate(), { shouldFocus: false });
    setSelectedTemplateIndex(nextIndex);
  }, [append, canAddTemplate, form]);

  const handleRemoveTemplate = useCallback(() => {
    const currentTemplates = form.getValues('templates') ?? [];
    if (templateSelectionDisabled || currentTemplates.length <= 1) return;
    const removeIndex = Math.min(
      selectedTemplateIndex,
      currentTemplates.length - 1,
    );
    remove(removeIndex);
    setSelectedTemplateIndex(
      Math.min(removeIndex, currentTemplates.length - 2),
    );
  }, [form, remove, selectedTemplateIndex, templateSelectionDisabled]);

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
              templateName={activeTemplate?.name}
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
                  <>
                    {templates.length > 0 && (
                      <div className="mb-6 flex flex-wrap items-center justify-between gap-3">
                        <Tabs
                          value={String(activeTemplateIndex)}
                          onValueChange={handleSelectTemplate}
                          className="min-w-0 flex-1"
                        >
                          <TabsList className="max-w-full justify-start overflow-x-auto">
                            {templates.map((template, index) => {
                              const label = getTemplateLabel(
                                t,
                                template,
                                index,
                              );
                              return (
                                <TabsTrigger
                                  key={fields[index]?.fieldKey ?? index}
                                  value={String(index)}
                                  title={label}
                                  className="flex-none"
                                >
                                  <TruncatedText
                                    as="span"
                                    className="min-w-0 max-w-40 truncate"
                                  >
                                    {label}
                                  </TruncatedText>
                                </TabsTrigger>
                              );
                            })}
                          </TabsList>
                        </Tabs>
                        {!templateSelectionDisabled && (
                          <div className="flex shrink-0 items-center gap-2">
                            <Button
                              type="button"
                              variant="outline"
                              size="sm"
                              disabled={!canAddTemplate}
                              onClick={handleAddTemplate}
                            >
                              <Plus className="size-4" />
                              {t('knowledgeCompilation.addTemplate')}
                            </Button>
                            {templates.length > 1 && (
                              <Button
                                type="button"
                                variant="ghost"
                                size="icon-sm"
                                aria-label={t(
                                  'knowledgeCompilation.removeTemplate',
                                )}
                                title={t('knowledgeCompilation.removeTemplate')}
                                onClick={handleRemoveTemplate}
                              >
                                <Trash2 className="size-4" />
                              </Button>
                            )}
                          </div>
                        )}
                      </div>
                    )}
                    <TemplateConfiguration
                      key={
                        fields[activeTemplateIndex]?.fieldKey ??
                        activeTemplateIndex
                      }
                      form={form}
                      builtins={builtins}
                      kindOptions={kindOptions}
                      selectedTemplateIndex={activeTemplateIndex}
                      templateSelectionDisabled={templateSelectionDisabled}
                    >
                      {isArtifacts && (
                        <BlueprintSection
                          form={form}
                          selectedTemplateIndex={activeTemplateIndex}
                          builtins={builtins}
                        />
                      )}
                    </TemplateConfiguration>
                  </>
                )}
              </SettingsFormLayout>
            </PageFrame>
          </section>
        </div>
      </form>
    </Form>
  );
}
