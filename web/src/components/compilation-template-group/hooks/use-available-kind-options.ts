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

import { CompilationTemplateKind } from '@/constants/compilation';
import { useMemo } from 'react';
import { UseFormReturn, useWatch } from 'react-hook-form';
import { FormSchemaType, TemplateSchemaType } from '../schema';

type KindOption = { label: string; value: string };

export const getAvailableKindOptions = (
  templates: Pick<TemplateSchemaType, 'kind'>[],
  kindOptions: KindOption[],
  selectedTemplateIndex?: number,
) => {
  const selectedKind =
    selectedTemplateIndex === undefined
      ? undefined
      : templates[selectedTemplateIndex]?.kind;
  const otherTemplates = templates.filter(
    (_, index) => index !== selectedTemplateIndex,
  );
  const usedKinds = new Set(otherTemplates.map((template) => template.kind));
  const hasWiki = usedKinds.has(CompilationTemplateKind.Artifacts);

  return kindOptions.filter(({ value }) => {
    if (value === selectedKind) return true;
    if (hasWiki || usedKinds.has(value)) return false;
    return (
      value !== CompilationTemplateKind.Artifacts || otherTemplates.length === 0
    );
  });
};

export const useAvailableKindOptions = (
  form: UseFormReturn<FormSchemaType>,
  kindOptions: KindOption[],
  selectedTemplateIndex: number,
) => {
  const templates = useWatch({ control: form.control, name: 'templates' });

  return useMemo(
    () =>
      getAvailableKindOptions(
        templates ?? [],
        kindOptions,
        selectedTemplateIndex,
      ),
    [kindOptions, selectedTemplateIndex, templates],
  );
};
