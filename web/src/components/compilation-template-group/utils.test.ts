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

import { buildFormFromLockedTemplate, sortSectionNames } from './utils';

describe('buildFormFromLockedTemplate', () => {
  it('preserves the selected builtin name, kind, and complete config', () => {
    const form = buildFormFromLockedTemplate({
      id: 'general',
      kind: 'general',
      display_name: 'General compilation',
      description: 'Compile a knowledge base',
      config: {
        global_rules: 'Keep the source meaning',
        entity: {
          description: 'Entities',
          fields: [{ type: 'string', description: 'Entity name' }],
        },
      },
    });

    expect(form.name).toBe('General compilation');
    expect(form.templates[0]).toMatchObject({
      name: 'General compilation',
      description: 'Compile a knowledge base',
      kind: 'general',
      config: {
        kind: 'general',
        global_rules: 'Keep the source meaning',
        entity: {
          fields: [{ type: 'string', description: 'Entity name' }],
        },
      },
    });
  });
});

describe('sortSectionNames', () => {
  it('prioritizes known sections and preserves remaining order and duplicates', () => {
    expect(
      sortSectionNames([
        'claim',
        'relation',
        'claim',
        'entity',
        'concept',
        'claim',
      ]),
    ).toEqual(['entity', 'relation', 'claim', 'claim', 'concept', 'claim']);
  });
});
