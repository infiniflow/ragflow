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

import { ICompilationTemplateBuiltin } from '@/interfaces/database/compilation-template';
import { useCallback, useState } from 'react';
import {
  FieldErrors,
  UseFormReturn,
  useFieldArray,
  useWatch,
} from 'react-hook-form';

import { FormSchemaType } from '../schema';
import {
  buildConfigFromBuiltin,
  isUntouchedBlankTemplate,
  nextAvailableTemplateKind,
  unusedTemplateName,
} from '../utils';

type UseGroupTemplateEditorOptions = {
  form: UseFormReturn<FormSchemaType>;
  kindOptions: { label: string; value: string }[];
  builtins: ICompilationTemplateBuiltin[];
};

export const useGroupTemplateEditor = ({
  form,
  kindOptions,
  builtins,
}: UseGroupTemplateEditorOptions) => {
  const { append, remove, update } = useFieldArray({
    control: form.control,
    name: 'templates',
    keyName: 'fieldId',
  });
  const templates = useWatch({ control: form.control, name: 'templates' });
  const templateList = templates ?? [];
  const [selectedTemplateIndex, setSelectedTemplateIndex] = useState(0);
  const selectedIndex = Math.min(
    selectedTemplateIndex,
    Math.max(templateList.length - 1, 0),
  );

  const nextKind = nextAvailableTemplateKind(templateList, kindOptions);

  const handleSelectTemplate = useCallback((index: number) => {
    setSelectedTemplateIndex(index);
  }, []);

  const handleAddTemplate = useCallback(() => {
    if (!nextKind) {
      return;
    }
    const builtin = builtins.find((item) => item.kind === nextKind.value);
    if (!builtin) {
      return;
    }
    const current = form.getValues('templates') ?? [];
    const nextTemplate = {
      name: unusedTemplateName(
        nextKind.label,
        current.map((item) => item.name),
      ),
      description: '',
      kind: nextKind.value,
      config: buildConfigFromBuiltin(builtin, nextKind.value),
    };
    if (current.length === 1 && isUntouchedBlankTemplate(current[0])) {
      update(0, nextTemplate);
      setSelectedTemplateIndex(0);
      return;
    }
    append(nextTemplate);
    setSelectedTemplateIndex(current.length);
  }, [append, builtins, form, nextKind, update]);

  const handleRemoveTemplate = useCallback(() => {
    const current = form.getValues('templates') ?? [];
    if (current.length <= 1) {
      return;
    }
    const nextIndex =
      selectedIndex >= current.length - 1 ? selectedIndex - 1 : selectedIndex;
    remove(selectedIndex);
    setSelectedTemplateIndex(nextIndex);
  }, [form, remove, selectedIndex]);

  const revealInvalidTemplate = useCallback(
    (errors: FieldErrors<FormSchemaType>) => {
      const templateErrors = errors.templates;
      if (!Array.isArray(templateErrors)) {
        return;
      }
      const index = templateErrors.findIndex((item) => item != null);
      if (index >= 0) {
        setSelectedTemplateIndex(index);
      }
    },
    [],
  );

  return {
    templateList,
    selectedTemplateIndex: selectedIndex,
    nextKind,
    handleSelectTemplate,
    handleAddTemplate,
    handleRemoveTemplate,
    revealInvalidTemplate,
  };
};
