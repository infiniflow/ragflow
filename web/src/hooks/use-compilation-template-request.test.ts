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
import { formatKindLabel } from '@/utils/compilation-template-util';

import { buildBuiltinKindOptions } from './use-compilation-template-request';

const builtin = (id: string, kind: string) =>
  ({ id, kind, display_name: id, config: {} }) as ICompilationTemplateBuiltin;

describe('buildBuiltinKindOptions', () => {
  it('offers the memory kinds the group editor creates templates for', () => {
    const options = buildBuiltinKindOptions([
      builtin('memory_notes', 'memory_notes'),
      builtin('memory_facts', 'memory_facts'),
      builtin('tree', 'tree'),
    ]);

    // Hiding these two is what kept them out of the kind dropdown.
    expect(options.map((option) => option.value)).toEqual([
      'memory_facts',
      'memory_notes',
      'tree',
    ]);
  });

  it('deduplicates kinds and ignores entries without one', () => {
    const options = buildBuiltinKindOptions([
      builtin('memory_notes', 'memory_notes'),
      builtin('page_index', 'page_index'),
      builtin('bare', ''),
    ]);

    expect(options).toEqual([
      { label: 'memory_notes', value: 'memory_notes' },
      { label: 'page_index', value: 'page_index' },
    ]);
  });
});

describe('formatKindLabel', () => {
  const t = ((key: string) => key) as never;

  it('names the memory kinds instead of capitalizing the raw id', () => {
    expect(formatKindLabel(t, 'memory_notes')).toBe('Memory Notes');
    expect(formatKindLabel(t, 'memory_facts')).toBe('Memory Facts');
  });

  it('keeps Ontology as the product name even when the locale translates it', () => {
    const translated = ((key: string) =>
      key === 'knowledgeCompilation.ontology' ? '本体' : key) as never;
    expect(formatKindLabel(translated, 'ontology')).toBe('Ontology');
  });
});
