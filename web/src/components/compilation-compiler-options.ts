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
  BUILTIN_COMPILER_OPTIONS,
  CompilationTemplateKind,
} from '@/constants/compilation';
import { ICompilationTemplateBuiltin } from '@/interfaces/database/compilation-template';

/**
 * Options for the direct-selection branch of the operator field: the memory
 * compilers the palette endpoint returned, with the shipped list merged in by
 * id so a failed, slow or empty palette response still offers them. Without the
 * fallback the selector silently degrades to the template groups alone, which
 * looks exactly like "no built-in compilers".
 *
 * Only the shipped memory compilers are offered; every other template is a
 * compilation operator reached through a template group, not a compiler the
 * field selects directly.
 */
export function buildBuiltinCompilerOptions(
  palette: ICompilationTemplateBuiltin[],
) {
  const byId = new Map<string, { label: string; value: string }>();
  palette.forEach((template) => {
    if (
      template.kind !== CompilationTemplateKind.MemoryNotes &&
      template.kind !== CompilationTemplateKind.MemoryFacts
    ) {
      return;
    }
    byId.set(template.id, {
      label: template.display_name
        ? `${template.display_name} (${template.id})`
        : template.id,
      value: template.id,
    });
  });
  BUILTIN_COMPILER_OPTIONS.forEach((compiler) => {
    if (!byId.has(compiler.id)) {
      byId.set(compiler.id, {
        label: `${compiler.displayName} (${compiler.id})`,
        value: compiler.id,
      });
    }
  });
  return Array.from(byId.values());
}
