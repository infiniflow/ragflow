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
import { buildBuiltinCompilerOptions } from './compilation-compiler-options';

function builtin(
  id: string,
  kind: string,
  displayName: string,
): ICompilationTemplateBuiltin {
  return {
    id,
    kind,
    display_name: displayName,
    description: '',
    config: {},
  } as ICompilationTemplateBuiltin;
}

describe('buildBuiltinCompilerOptions', () => {
  it('offers the memory compilers even when the palette request returns nothing', () => {
    const options = buildBuiltinCompilerOptions([]);
    expect(options.map((option) => option.value)).toEqual([
      'memory_notes',
      'memory_facts',
    ]);
    // The id is appended so a truncated display name still identifies the
    // compiler in the selector.
    expect(options.find((o) => o.value === 'memory_notes')?.label).toContain(
      '(memory_notes)',
    );
  });

  it('prefers the palette display name', () => {
    const options = buildBuiltinCompilerOptions([
      builtin('memory_notes', 'memory_notes', 'Renamed notes'),
    ]);
    expect(options.find((o) => o.value === 'memory_notes')?.label).toBe(
      'Renamed notes (memory_notes)',
    );
    // The shipped entry is not duplicated.
    expect(options.filter((o) => o.value === 'memory_notes')).toHaveLength(1);
  });

  it('ignores palette templates that are not shipped compilers', () => {
    const options = buildBuiltinCompilerOptions([
      builtin('tree', 'tree', 'Tree'),
      builtin('custom_compiler', 'knowledge_graph', 'Custom compiler'),
    ]);
    expect(options.map((option) => option.value)).toEqual([
      'memory_notes',
      'memory_facts',
    ]);
  });
});
