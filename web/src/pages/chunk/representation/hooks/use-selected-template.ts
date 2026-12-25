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

import {
  type IStructureGraphTemplate,
  type StructureTemplateKind,
} from '@/interfaces/database/document-structure';
import { useMemo, useState } from 'react';

export function useSelectedTemplate(templates: IStructureGraphTemplate[]) {
  const [selectedTemplateId, setSelectedTemplateId] = useState<string>('');

  const effectiveSelectedTemplateId = useMemo(() => {
    // Keywords search returns a single bucket that may not be the selected
    // template — fall back to the first template instead of rendering nothing.
    if (
      templates.some((template) => template.template_id === selectedTemplateId)
    ) {
      return selectedTemplateId;
    }
    return templates[0]?.template_id || '';
  }, [selectedTemplateId, templates]);

  const selectedTemplate = useMemo(() => {
    return templates.find(
      (template) => template.template_id === effectiveSelectedTemplateId,
    );
  }, [templates, effectiveSelectedTemplateId]);

  const selectedKind = useMemo(
    () => selectedTemplate?.kind ?? ('' as StructureTemplateKind),
    [selectedTemplate],
  );

  return {
    selectedTemplateId: effectiveSelectedTemplateId,
    setSelectedTemplateId,
    selectedTemplate,
    selectedKind,
  };
}
