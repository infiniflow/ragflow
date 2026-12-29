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
  transformFormToPayload,
  transformGroupDetailToForm,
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

describe('transformFormToPayload', () => {
  const groupDetail = (templateNames: string[]) =>
    ({
      id: 'group-1',
      name: 'Contract review',
      description: 'Everything we extract from contracts',
      templates: templateNames.map((name) => ({
        id: name,
        name,
        description: `${name} description`,
        kind: 'knowledge_graph',
        config: { kind: 'knowledge_graph' },
      })),
    }) as never;

  it('keeps the name and description of a group with several templates', () => {
    const payload = transformFormToPayload(
      transformGroupDetailToForm(groupDetail(['Parties', 'Clauses'])),
    );
    expect(payload).toMatchObject({
      name: 'Contract review',
      description: 'Everything we extract from contracts',
      templates: [
        { name: 'Parties', description: 'Parties description' },
        { name: 'Clauses', description: 'Clauses description' },
      ],
    });
  });

  it('names a group after its only template', () => {
    const form = transformGroupDetailToForm(groupDetail(['Contract review']));
    form.templates[0].name = 'Lease review';
    form.templates[0].description = 'Lease terms';

    expect(transformFormToPayload(form)).toMatchObject({
      name: 'Lease review',
      description: 'Lease terms',
      templates: [{ name: 'Lease review', description: 'Lease terms' }],
    });
  });

  it('names a new group of several templates after its first template', () => {
    const { templates } = transformGroupDetailToForm(
      groupDetail(['Parties', 'Clauses']),
    );

    expect(
      transformFormToPayload({ name: '', description: '', templates }),
    ).toMatchObject({
      name: 'Parties',
      description: 'Parties description',
      templates: [{ name: 'Parties' }, { name: 'Clauses' }],
    });
  });
});
