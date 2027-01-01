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
  buildFormFromLockedTemplate,
  buildGroupUpdatePayload,
  sortSectionNames,
  transformDetailToForm,
  transformTemplateToPayload,
} from './utils';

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

/**
 * The builtin ontology template declares more than the editor models:
 * `config.base_uri` at the top level and `entity.output_fields` inside a section.
 * Both used to be destroyed by a read/write cycle — the form read them as
 * sections and wrote back an empty one — so saving a template silently dropped
 * them.
 */
const ontologyDetail = (): any => ({
  id: 'tpl-1',
  name: 'Ontology',
  description: '',
  kind: 'ontology',
  config: {
    kind: 'ontology',
    base_uri: 'http://example.org/ontology#',
    global_rules: '',
    rechunk: false,
    rechunk_rules: '',
    entity: {
      description: 'The classes.',
      output_fields: [{ name: 'name', shape: 'text', required: true }],
      fields: [
        {
          type: 'person',
          label: 'Person',
          description: 'A human.',
          parent: '',
          rule: '',
        },
      ],
    },
    relation: {
      fields: [
        {
          type: 'birth_date',
          kind: 'datatype',
          domain: 'person',
          range: '',
          datatype: 'date',
          label: 'birth date',
          description: 'When someone was born.',
          rule: '',
        },
      ],
    },
  },
});

describe('compilation template round trip', () => {
  it('keeps base_uri, which is not a section', () => {
    const payload = transformTemplateToPayload(
      transformDetailToForm(ontologyDetail()),
    );
    expect((payload.config as any).base_uri).toBe(
      'http://example.org/ontology#',
    );
  });

  it('keeps a section key the field editor does not model', () => {
    const payload = transformTemplateToPayload(
      transformDetailToForm(ontologyDetail()),
    );
    expect((payload.config as any).entity.output_fields).toEqual([
      { name: 'name', shape: 'text', required: true },
    ]);
  });

  it('keeps the ontology sections themselves', () => {
    const payload = transformTemplateToPayload(
      transformDetailToForm(ontologyDetail()),
    );
    expect((payload.config as any).entity.fields).toHaveLength(1);
    expect((payload.config as any).relation.fields[0].datatype).toBe('date');
  });
});

describe('buildGroupUpdatePayload', () => {
  const templates = [
    {
      id: 'tpl-1',
      name: 'model',
      description: 'the ontology',
      kind: 'ontology',
      config: { kind: 'ontology', entity: { fields: [] } },
    },
    {
      id: 'tpl-2',
      name: 'chunks',
      description: '',
      kind: 'text',
      config: { kind: 'text' },
    },
  ] as never;

  // The group endpoint validates every child as a complete template, so dropping
  // the name here is what produced "102 invalid template name" on the drift fixes.
  it('keeps every child name and description', () => {
    const payload = buildGroupUpdatePayload(
      templates,
      'tpl-1',
      (config) => config,
    );
    expect(payload.templates?.map((item) => item.name)).toEqual([
      'model',
      'chunks',
    ]);
    expect(payload.templates?.[0].description).toBe('the ontology');
    expect(payload.templates?.map((item) => item.id)).toEqual([
      'tpl-1',
      'tpl-2',
    ]);
  });

  it('patches only the target template and leaves the others untouched', () => {
    const payload = buildGroupUpdatePayload(templates, 'tpl-1', (config) => ({
      ...config,
      entity: { fields: [{ type: 'invoice' }] },
    }));
    expect(payload.templates?.[0].config.entity).toEqual({
      fields: [{ type: 'invoice' }],
    });
    expect(payload.templates?.[1].config).toEqual({ kind: 'text' });
  });
});

describe('wiki page scope', () => {
  const wikiTemplate = (config: Record<string, unknown>): any => ({
    id: 'tpl-wiki',
    name: 'Brand wiki',
    description: '',
    kind: 'wiki',
    config: {
      kind: 'wiki',
      entity: { description: '', fields: [{ type: 'brand' }] },
      ...config,
    },
  });
  const save = (config: Record<string, unknown>) =>
    transformTemplateToPayload(transformDetailToForm(wikiTemplate(config)))
      .config;

  it.each(['entities', 'configured_entities'])(
    'keeps %s through a load and save in entity mode',
    (scope) => {
      expect(save({ mode: 'entity', page_scope: scope }).page_scope).toBe(
        scope,
      );
    },
  );

  it.each([
    ['the scope was never set', { mode: 'entity' }],
    ['the scope is the default', { mode: 'entity', page_scope: 'all' }],
    [
      'the template uses topic mode',
      { mode: 'topic', page_scope: 'configured_entities' },
    ],
  ])('sends no scope when %s', (_, config) => {
    expect(save(config)).not.toHaveProperty('page_scope');
  });

  it('copies the scope of a builtin template as a plain value', () => {
    const form = buildFormFromLockedTemplate({
      ...wikiTemplate({ mode: 'entity', page_scope: 'entities' }),
      display_name: 'Wiki',
    });

    expect(form.templates[0].config.page_scope).toBe('entities');
  });

  it.each([
    ['', 'all'],
    [' Entities ', 'entities'],
    [' CONFIGURED_ENTITIES ', 'configured_entities'],
    [' ALL ', 'all'],
  ])(
    'normalizes accepted stored scope %j to %s when loading the form',
    (raw, normalized) => {
      const form = transformDetailToForm(
        wikiTemplate({ mode: 'entity', page_scope: raw }),
      );

      expect(form.config.page_scope).toBe(normalized);
      expect(transformTemplateToPayload(form).config.page_scope).toBe(
        normalized === 'all' ? undefined : normalized,
      );
    },
  );

  it('normalizes accepted builtin scope when loading a locked template', () => {
    for (const [raw, normalized] of [
      ['', 'all'],
      [' Entities ', 'entities'],
      [' Configured_Entities ', 'configured_entities'],
    ]) {
      const form = buildFormFromLockedTemplate({
        ...wikiTemplate({ mode: 'entity', page_scope: raw }),
        display_name: 'Wiki',
      });

      expect(form.templates[0].config.page_scope).toBe(normalized);
    }
  });

  it('preserves an unknown scope for the backend to reject', () => {
    const form = transformDetailToForm(
      wikiTemplate({ mode: 'entity', page_scope: ' Brands ' }),
    );

    expect(form.config.page_scope).toBe(' Brands ');
  });
});
