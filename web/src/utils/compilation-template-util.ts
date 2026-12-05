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
import { TFunction } from 'i18next';
import { capitalize, lowerCase } from 'lodash';

export function formatKindLabel(t: TFunction, kind: string): string {
  if (kind === CompilationTemplateKind.Artifacts) {
    return 'Wiki';
  }
  if (kind === CompilationTemplateKind.KnowledgeGraph) {
    return t('knowledgeCompilation.graph');
  }
  if (kind === CompilationTemplateKind.PageIndex) {
    return 'PageIndex';
  }
  if (kind === CompilationTemplateKind.MindMap) {
    return 'Mindmap';
  }
  if (kind === CompilationTemplateKind.MemoryNotes) {
    return 'Memory Notes';
  }
  if (kind === CompilationTemplateKind.MemoryFacts) {
    return 'Memory Facts';
  }
  return capitalize(lowerCase(kind));
}
export const isCreateCompilationTemplateGroup = (
  id?: string,
): id is undefined => {
  return !id;
};
