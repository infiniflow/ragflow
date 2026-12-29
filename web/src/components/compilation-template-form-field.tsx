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

import { RAGFlowFormItem } from '@/components/ragflow-form';
import { useCompilationTemplateGroupOptions } from '@/hooks/use-compilation-template-group-request';
import { buildBuiltinCompilerOptions } from './compilation-compiler-options';
import { useFetchBuiltinCompilationTemplates } from '@/hooks/use-compilation-template-request';
import { ICompilationTemplateGroup } from '@/interfaces/database/compilation-template';
import { TriangleAlert } from 'lucide-react';
import { useCallback, useMemo, useState } from 'react';
import { useFormContext } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { CreateCompilationTemplateGroupDialog } from './create-compilation-template-group-dialog';
import { SelectWithSearch } from './originui/select-with-search';

type CompilationTemplateFormFieldProps = {
  horizontal?: boolean;
  name?: string;
  accessUserId?: string;
  /**
   * Field that stores a built-in template id. When set, the built-in memory
   * templates (memory_notes / memory_facts) join the list and are written to
   * this field instead of the group field.
   *
   * They have to be selected by template id: they live on disk, are never
   * inserted into the compilation_template table and belong to no group, so a
   * group-only list can never show them. Only a pipeline node can reference a
   * template directly — parser_config keeps using the group field alone.
   */
  templateIdName?: string;
  /**
   * Field that stores a builtin compiler id (`builtin_compiler_id`). When set,
   * every compiler shipped with the product is offered — not only the memory
   * ones — and the selection is written here, where the backend resolves it
   * from disk and never from the tenant's template table.
   *
   * `templateIdName` remains the fallback for a canvas saved before this field
   * existed: its value is still shown, and picking a builtin migrates the
   * selection on the next change.
   */
  builtinCompilerName?: string;
};

export function CompilationTemplateFormField({
  horizontal,
  name = 'parser_config.compilation_template_group_id',
  accessUserId,
  templateIdName,
  builtinCompilerName,
}: CompilationTemplateFormFieldProps) {
  const { t } = useTranslation();
  const { getValues, setValue, watch } = useFormContext();
  const {
    options: groupOptions,
    isFetched,
    isError,
  } = useCompilationTemplateGroupOptions(accessUserId);
  const { memoryTemplates, loading: builtinsLoading } =
    useFetchBuiltinCompilationTemplates();
  const [createDialogOpen, setCreateDialogOpen] = useState(false);

  // Direct selection only offers the memory compilers: every other kind comes
  // from a template group, so it is not a compiler this field selects.
  const offersDirectSelection = Boolean(templateIdName || builtinCompilerName);

  const templateOptions = useMemo(
    () =>
      offersDirectSelection ? buildBuiltinCompilerOptions(memoryTemplates) : [],
    [memoryTemplates, offersDirectSelection],
  );

  // Two groups so "a template group I own" and "a compiler that ships with the
  // product" are told apart in the same control. The builtin compilers come
  // first: they are always available, while a tenant may have no groups at all.
  const options = useMemo(() => {
    const groups: {
      label: string;
      options: { label: string; value: string }[];
    }[] = [];
    if (templateOptions.length) {
      groups.push({
        label: t('knowledgeConfiguration.builtinCompilers'),
        options: templateOptions,
      });
    }
    if (groupOptions.length) {
      groups.push({
        label: t('knowledgeConfiguration.templateGroups'),
        options: groupOptions,
      });
    }
    return groups;
  }, [groupOptions, t, templateOptions]);

  const templateIds = useMemo(
    () => new Set(templateOptions.map((option) => option.value)),
    [templateOptions],
  );

  const selectedGroupId = watch(name) as string | undefined;
  const selectedTemplateId = templateIdName
    ? (watch(templateIdName) as string | undefined)
    : undefined;
  const selectedBuiltinCompilerId = builtinCompilerName
    ? (watch(builtinCompilerName) as string | undefined)
    : undefined;

  // Zero-arg wrapper: labelLink.onClick is wired to a DOM click, whose event
  // would be read as the updater value if setCreateDialogOpen were passed
  // directly.
  const openCreateDialog = useCallback(() => {
    setCreateDialogOpen(true);
  }, []);

  // Adopt the freshly created group only when the field is still empty — an
  // existing selection is the user's and must survive template creation.
  const adoptCreatedGroup = useCallback(
    (group: ICompilationTemplateGroup) => {
      const hasSelection =
        getValues(name) ||
        (templateIdName && getValues(templateIdName)) ||
        (builtinCompilerName && getValues(builtinCompilerName));
      if (!hasSelection) {
        setValue(name, group.id, { shouldDirty: true, shouldValidate: true });
      }
    },
    [builtinCompilerName, getValues, name, setValue, templateIdName],
  );

  // A group, a built-in template or a builtin compiler lives in one of three
  // fields; the select shows whichever is set and clears the others on change so
  // a node never resolves more than one.
  const handleChange = useCallback(
    (value: string) => {
      if (!templateIdName && !builtinCompilerName) {
        setValue(name, value, { shouldDirty: true, shouldValidate: true });
        return;
      }
      const isTemplate = templateIds.has(value);
      if (builtinCompilerName) {
        setValue(builtinCompilerName, isTemplate ? value : undefined, {
          shouldDirty: true,
          shouldValidate: true,
        });
      }
      if (templateIdName) {
        setValue(
          templateIdName,
          !builtinCompilerName && isTemplate ? value : undefined,
          {
            shouldDirty: true,
            shouldValidate: true,
          },
        );
      }
      setValue(name, isTemplate ? undefined : value, {
        shouldDirty: true,
        shouldValidate: true,
      });
    },
    [builtinCompilerName, name, setValue, templateIdName, templateIds],
  );

  // Required means "a group, a template or a builtin compiler was chosen", not
  // "a group was chosen": the group field is empty whenever one of the other two
  // is selected.
  const validateSelection = useCallback(
    (value: unknown) =>
      Boolean(value) ||
      Boolean(
        (templateIdName && getValues(templateIdName)) ||
        (builtinCompilerName && getValues(builtinCompilerName)),
      ),
    [builtinCompilerName, getValues, templateIdName],
  );

  // A group outside the selected owner's list has no resolvable name here, so
  // show its raw id. Styled like MissingModelLabel.
  const renderMissingGroup = useCallback(
    (missingValue: string) => (
      <span className="flex items-center gap-1.5 text-text-disabled">
        <TriangleAlert className="size-4 flex-shrink-0" />
        <span className="truncate">{missingValue}</span>
      </span>
    ),
    [],
  );

  return (
    <>
      <RAGFlowFormItem
        name={name}
        label={t('knowledgeConfiguration.compilationTemplate')}
        labelLink={{
          text: t('knowledgeConfiguration.createTemplate'),
          onClick: openCreateDialog,
        }}
        className="pb-4"
        horizontal={horizontal}
        required
        rules={
          templateIdName || builtinCompilerName
            ? { validate: validateSelection }
            : undefined
        }
      >
        {(field) => (
          <SelectWithSearch
            value={
              selectedBuiltinCompilerId ||
              selectedTemplateId ||
              (selectedGroupId ?? field.value)
            }
            onChange={
              templateIdName || builtinCompilerName
                ? handleChange
                : field.onChange
            }
            options={options}
            loading={
              !isFetched ||
              isError ||
              (Boolean(templateIdName || builtinCompilerName) &&
                builtinsLoading)
            }
            renderMissingValue={renderMissingGroup}
          />
        )}
      </RAGFlowFormItem>
      <CreateCompilationTemplateGroupDialog
        open={createDialogOpen}
        onOpenChange={setCreateDialogOpen}
        onCreated={adoptCreatedGroup}
      />
    </>
  );
}
