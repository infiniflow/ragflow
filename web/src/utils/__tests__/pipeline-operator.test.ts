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
  buildOperatorNode,
  buildPipelineOperatorNodes,
  getOperatorType,
  mergePipelineOperatorForm,
  transformApiConfigToForm,
  transformFormConfigToApi,
} from '@/utils/pipeline-operator';

const extractorNode = {
  id: 'Extractor:AutoExtractDefault',
  data: { form: {} },
} as any;

describe('GeneralChunker operator bridge', () => {
  it('recognizes and transforms the built-in general chunker config', () => {
    expect(getOperatorType('GeneralChunker:SixApplesFall')).toBe(
      'GeneralChunker',
    );

    const form = transformApiConfigToForm('GeneralChunker', {
      chunk_token_size: 512,
      delimiters: ['\n', ';'],
      overlapped_percent: 0.1,
      table_context_size: 2,
      image_context_size: 3,
    });
    expect(form.delimiters).toEqual([{ value: '\n' }, { value: ';' }]);
    expect(form.table_context_size).toBe(2);
    expect(form.image_context_size).toBe(3);
    expect(form).not.toHaveProperty('image_table_context_window');
    expect(form).not.toHaveProperty('delimiter_mode');

    const api = transformFormConfigToApi('GeneralChunker', {
      delimiter_mode: 'delimiter',
      chunk_token_size: 512,
      delimiters: [{ value: '\n' }, { value: ';' }],
      children_delimiters: [],
      enable_children: false,
      overlapped_percent: 10,
      table_context_size: 2,
      image_context_size: 3,
    });
    expect(api.delimiters).toEqual(['\n', ';']);
    expect(api.table_context_size).toBe(2);
    expect(api.image_context_size).toBe(3);
    expect(api).not.toHaveProperty('delimiter_mode');
  });

  it('keeps an empty delimiter list empty (no legacy re-seed)', () => {
    // The general chunker never had the 'token_size' tab, so an empty saved
    // list is always a deliberate choice (pure token-size chunking).
    const form = transformApiConfigToForm('GeneralChunker', {
      chunk_token_size: 512,
      delimiters: [],
      overlapped_percent: 0,
    });
    expect(form.delimiters).toEqual([]);
  });
});

describe('TokenChunker delimiter seeding on load', () => {
  it('keeps an empty list saved by the current form empty', () => {
    const form = transformApiConfigToForm('TokenChunker', {
      delimiter_mode: 'delimiter',
      chunk_token_size: 512,
      delimiters: [],
      overlapped_percent: 0,
    });
    expect(form.delimiters).toEqual([]);
    expect(form.delimiter_mode).toBe('delimiter');
  });

  it('keeps an empty list in one mode empty', () => {
    const form = transformApiConfigToForm('TokenChunker', {
      delimiter_mode: 'one',
      chunk_token_size: 512,
      delimiters: [],
      overlapped_percent: 0,
    });
    expect(form.delimiters).toEqual([]);
    expect(form.delimiter_mode).toBe('one');
  });

  it('re-seeds the default row for legacy token_size nodes', () => {
    // Nodes saved under the removed 'token_size' tab persisted an empty list;
    // seed the default '\n' row so the merged 'delimiter' tab is not blank.
    const form = transformApiConfigToForm('TokenChunker', {
      delimiter_mode: 'token_size',
      chunk_token_size: 512,
      delimiters: [],
      overlapped_percent: 0,
    });
    expect(form.delimiters).toEqual([{ value: '\n' }]);
    expect(form.delimiter_mode).toBe('delimiter');
  });

  it('re-seeds the default row when the mode is absent (older DSLs)', () => {
    const form = transformApiConfigToForm('TokenChunker', {
      chunk_token_size: 512,
      delimiters: [],
      overlapped_percent: 0,
    });
    expect(form.delimiters).toEqual([{ value: '\n' }]);
    expect(form.delimiter_mode).toBe('delimiter');
  });

  it('derives enable_children from a non-empty children list', () => {
    // Configs saved before the enable_children toggle existed carry children
    // delimiters without the flag.
    const form = transformApiConfigToForm('TokenChunker', {
      delimiter_mode: 'delimiter',
      chunk_token_size: 512,
      delimiters: ['\n'],
      children_delimiters: ['|'],
      overlapped_percent: 0,
    });
    expect(form.enable_children).toBe(true);
    expect(form.children_delimiters).toEqual([{ value: '|' }]);
  });
});

describe('Parser nested setups compatibility', () => {
  it('lifts a legacy nested "setups" object into file families', () => {
    const form = transformApiConfigToForm('Parser', {
      setups: {
        pdf: { parse_method: 'vision', pages: [[1, 3]] },
      },
    });
    expect(form.setups).toHaveLength(1);
    expect(form.setups[0].fileFormat).toBe('pdf');
    expect(form.setups[0].parse_method).toBe('vision');
    expect(form.setups[0].pages).toEqual([{ from: 1, to: 3 }]);
  });

  it('keeps flat file families unchanged', () => {
    const form = transformApiConfigToForm('Parser', {
      pdf: { parse_method: 'deepdoc' },
    });
    expect(form.setups).toHaveLength(1);
    expect(form.setups[0].fileFormat).toBe('pdf');
    expect(form.setups[0].parse_method).toBe('deepdoc');
  });

  it('skips non-family keys such as outputs', () => {
    const form = transformApiConfigToForm('Parser', {
      outputs: { html: { type: 'string' } },
      pdf: { parse_method: 'deepdoc' },
    });
    const families = form.setups.map((s: any) => s.fileFormat);
    expect(families).toEqual(['pdf']);
  });

  it('does not surface "setups" as a file family in buildOperatorNode', () => {
    const node = buildOperatorNode(
      {
        id: 'Parser:HipSignsRhyme',
        data: {
          form: { setups: [{ fileFormat: 'pdf', parse_method: 'naive' }] },
        },
      } as any,
      {
        'Parser:HipSignsRhyme': {
          setups: { pdf: { parse_method: 'vision' } },
        },
      },
    );

    const form = (node.data as Record<string, any>).form;
    const families = form.setups.map((s: any) => s.fileFormat);
    expect(families).not.toContain('setups');
    const pdf = form.setups.find((s: any) => s.fileFormat === 'pdf');
    expect(pdf?.parse_method).toBe('vision');
  });
});

describe('Parser remove_toc round trip for Word and HTML', () => {
  const roundTrip = (config: Record<string, any>): Record<string, any> =>
    JSON.parse(
      JSON.stringify(
        transformFormConfigToApi(
          'Parser',
          transformApiConfigToForm('Parser', config),
        ),
      ),
    );

  it.each([true, false])('keeps a saved remove_toc of %s', (removeToc) => {
    const saved = roundTrip({
      docx: { remove_toc: removeToc },
      html: { remove_toc: removeToc },
    });
    expect(saved.docx.remove_toc).toBe(removeToc);
    expect(saved.html.remove_toc).toBe(removeToc);
  });

  it('does not add remove_toc to a config without it', () => {
    const saved = roundTrip({ docx: {}, html: {} });
    expect(saved.docx).not.toHaveProperty('remove_toc');
    expect(saved.html).not.toHaveProperty('remove_toc');
  });
});

describe('buildOperatorNode dataset-level metadata precedence', () => {
  it('seeds the extractor metadata toggle from the dataset-level object', () => {
    const node = buildOperatorNode(extractorNode, {
      'Extractor:AutoExtractDefault': {
        llm_id: 'llm-a',
        metadata: { enabled: false, metadata: [], built_in_metadata: [] },
      },
      metadata: {
        enabled: true,
        metadata: [],
        built_in_metadata: [{ key: 'update_time', type: 'time' }],
      },
    });

    const form = (node.data as Record<string, any>).form;
    expect(form.metadata.enabled).toBe(true);
    expect(form.metadata.built_in_metadata).toEqual([
      { key: 'update_time', type: 'time' },
    ]);
  });

  it('falls back to the per-node metadata group without a dataset-level object', () => {
    const node = buildOperatorNode(extractorNode, {
      'Extractor:AutoExtractDefault': {
        llm_id: 'llm-a',
        metadata: {
          enabled: true,
          metadata: [],
          built_in_metadata: [{ key: 'file_name', type: 'string' }],
        },
      },
    });

    const form = (node.data as Record<string, any>).form;
    expect(form.metadata.enabled).toBe(true);
    expect(form.metadata.built_in_metadata).toEqual([
      { key: 'file_name', type: 'string' },
    ]);
  });

  it('ignores a flat metadata array at the top level', () => {
    const node = buildOperatorNode(extractorNode, {
      'Extractor:AutoExtractDefault': {
        llm_id: 'llm-a',
        metadata: { enabled: false, metadata: [], built_in_metadata: [] },
      },
      metadata: [{ key: 'category', type: 'string' }],
    });

    const form = (node.data as Record<string, any>).form;
    expect(form.metadata.enabled).toBe(false);
  });

  it('ignores an object without the metadata group shape', () => {
    const node = buildOperatorNode(extractorNode, {
      'Extractor:AutoExtractDefault': {
        llm_id: 'llm-a',
        metadata: { enabled: false, metadata: [], built_in_metadata: [] },
      },
      metadata: { enabled: 'yes', metadata: [], built_in_metadata: [] },
    });

    const form = (node.data as Record<string, any>).form;
    expect(form.metadata.enabled).toBe(false);
  });

  it('does not touch non-extractor operators', () => {
    const node = buildOperatorNode(
      {
        id: 'Tokenizer:SomeNode',
        data: { form: {} },
      } as any,
      {
        'Tokenizer:SomeNode': { fields: 'text' },
        metadata: {
          enabled: true,
          metadata: [],
          built_in_metadata: [],
        },
      },
    );

    const form = (node.data as Record<string, any>).form;
    expect(form.fields).toBe('text');
    expect(form).not.toHaveProperty('metadata');
  });
});

describe('TitleChunker per-method config round trip', () => {
  it('keeps hierarchy and group rules independent across load and save', () => {
    const form = transformApiConfigToForm('TitleChunker', {
      method: 'hierarchy',
      hierarchy: 3,
      levels: [['^#[^#]']],
      chunk_token_cap: 1024,
      hierarchyHierarchy: '3',
      hierarchyGroup: '0',
      hierarchyRules: [{ levels: [{ expression: '^#[^#]' }] }],
      groupRules: [{ levels: [{ expression: '第[0-9]+章' }] }],
    });
    expect(form.hierarchyRules).toEqual([
      { levels: [{ expression: '^#[^#]' }] },
    ]);
    expect(form.groupRules).toEqual([
      { levels: [{ expression: '第[0-9]+章' }] },
    ]);
    expect(form.hierarchyHierarchy).toBe('3');
    expect(form.hierarchyGroup).toBe('0');
    // The shared backend-facing cap seeds both per-method fields on load.
    expect(form.hierarchyChunkTokenCap).toBe(1024);
    expect(form.groupChunkTokenCap).toBe(1024);
    expect(form).not.toHaveProperty('levels');
    expect(form).not.toHaveProperty('hierarchy');
    expect(form).not.toHaveProperty('chunk_token_cap');

    // Switch to group mode, edit only the group rules and the group cap, and
    // save: the shared levels/hierarchy/chunk_token_cap keys carry the active
    // method's values while the hierarchy config survives untouched under its
    // own keys.
    const api = transformFormConfigToApi('TitleChunker', {
      ...form,
      method: 'group',
      hierarchyGroup: '2',
      groupRules: [
        { levels: [{ expression: '第[0-9]+章' }] },
        { levels: [{ expression: '第[0-9]+节' }] },
      ],
      groupChunkTokenCap: 2048,
    });
    expect(api.method).toBe('group');
    expect(api.levels).toEqual([['第[0-9]+章'], ['第[0-9]+节']]);
    expect(api.hierarchy).toBe(2);
    expect(api.chunk_token_cap).toBe(2048);
    expect(api.hierarchyRules).toEqual([
      { levels: [{ expression: '^#[^#]' }] },
    ]);
    expect(api.groupRules).toEqual([
      { levels: [{ expression: '第[0-9]+章' }] },
      { levels: [{ expression: '第[0-9]+节' }] },
    ]);
    expect(api.hierarchyHierarchy).toBe('3');
    expect(api.hierarchyGroup).toBe('2');
    expect(api.hierarchyChunkTokenCap).toBe(1024);
    expect(api.groupChunkTokenCap).toBe(2048);
    expect(api).not.toHaveProperty('rules');
  });

  it('resolves the shared chunk_token_cap from the active method on save', () => {
    const base = {
      hierarchyHierarchy: '3',
      hierarchyGroup: '0',
      hierarchyRules: [{ levels: [{ expression: '^#[^#]' }] }],
      groupRules: [{ levels: [{ expression: '第[0-9]+章' }] }],
      hierarchyChunkTokenCap: 1024,
      groupChunkTokenCap: 2048,
    };
    expect(
      transformFormConfigToApi('TitleChunker', {
        ...base,
        method: 'hierarchy',
      }).chunk_token_cap,
    ).toBe(1024);
    expect(
      transformFormConfigToApi('TitleChunker', { ...base, method: 'group' })
        .chunk_token_cap,
    ).toBe(2048);
  });

  it('falls back to a stored shared chunk_token_cap when split keys are absent', () => {
    // Canvas snapshots saved before the split carry only the shared key; the
    // save path must preserve it instead of dropping the configured cap.
    const api = transformFormConfigToApi('TitleChunker', {
      method: 'hierarchy',
      hierarchyHierarchy: '3',
      hierarchyRules: [{ levels: [{ expression: '^#[^#]' }] }],
      groupRules: [{ levels: [{ expression: '第[0-9]+章' }] }],
      chunk_token_cap: 777,
    });
    expect(api.chunk_token_cap).toBe(777);
  });

  it('migrates a legacy levels-only config into both method rule sets', () => {
    const form = transformApiConfigToForm('TitleChunker', {
      method: 'hierarchy',
      hierarchy: 2,
      levels: [['^##']],
    });
    expect(form.hierarchyRules).toEqual([{ levels: [{ expression: '^##' }] }]);
    expect(form.groupRules).toEqual([{ levels: [{ expression: '^##' }] }]);
  });
});

describe('mergePipelineOperatorForm', () => {
  const nodeForm = {
    enable_vision_enhancement: true,
    vlm: { llm_id: 'default-vlm' },
    setups: [{ fileFormat: 'pdf' }],
  };

  it('keeps the resolved model when the saved model is empty', () => {
    const merged = mergePipelineOperatorForm('Parser:parse', nodeForm, {
      enable_vision_enhancement: true,
      vlm: { llm_id: '' },
    });

    expect(merged.vlm?.llm_id).toBe('default-vlm');
  });

  it('lets a saved model win', () => {
    const merged = mergePipelineOperatorForm('Parser:parse', nodeForm, {
      enable_vision_enhancement: true,
      vlm: { llm_id: 'model-B' },
    });

    expect(merged.vlm?.llm_id).toBe('model-B');
  });

  it('leaves non-parser operators unchanged', () => {
    const merged = mergePipelineOperatorForm(
      'TitleChunker',
      { vision: { llm_id: 'default-vlm' } },
      { vision: { enabled: true, llm_id: '' } },
    );

    expect(merged.vision?.llm_id).toBe('');
  });
});

describe('memory pipeline graph', () => {
  const memoryDsl = {
    components: {
      'MemoryMessage:memory_notes': {
        obj: { component_name: 'MemoryMessage', params: {} },
        upstream: [],
        downstream: ['Compiler:memory_notes'],
      },
      'Compiler:memory_notes': {
        obj: {
          component_name: 'Compiler',
          params: { builtin_compiler_id: 'memory_notes' },
        },
        upstream: ['MemoryMessage:memory_notes'],
        downstream: [],
      },
    },
    graph: {
      nodes: [
        {
          id: 'MemoryMessage:memory_notes',
          data: {
            label: 'MemoryMessage',
            name: 'MemoryMessage:memory_notes',
          },
          position: { x: 0, y: 0 },
          type: 'ragNode',
        },
        {
          id: 'Compiler:memory_notes',
          data: { label: 'Compiler', name: 'Compiler:memory_notes' },
          position: { x: 200, y: 0 },
          type: 'compilationNode',
        },
      ],
      edges: [
        {
          id: 'e1',
          source: 'MemoryMessage:memory_notes',
          sourceHandle: 'start',
          target: 'Compiler:memory_notes',
          targetHandle: 'end',
        },
      ],
    },
  } as any;

  it('starts from the memory entry instead of File and keeps the compiler selection', () => {
    const nodes = buildPipelineOperatorNodes(memoryDsl);

    // The entry node carries no operator form, so only the Compiler is a tab.
    expect(nodes.map((node) => node.data.operatorId)).toEqual([
      'Compiler:memory_notes',
    ]);
    // The params live in dsl.components and must reach the operator form, or the
    // compiler field opens empty.
    expect(nodes[0].data.form.builtin_compiler_id).toBe('memory_notes');
  });

  it('keeps the File-pipeline behaviour when the root is File', () => {
    const fileDsl = {
      components: {
        File: {
          obj: { component_name: 'File', params: {} },
          upstream: [],
          downstream: ['Compiler:general'],
        },
        'Compiler:general': {
          obj: {
            component_name: 'Compiler',
            params: { builtin_compiler_id: 'memory_facts' },
          },
          upstream: ['File'],
          downstream: [],
        },
      },
      graph: {
        nodes: [
          {
            id: 'File',
            data: { label: 'File', name: 'File' },
            position: { x: 0, y: 0 },
            type: 'beginNode',
          },
          {
            id: 'Compiler:general',
            data: { label: 'Compiler', name: 'Compiler:general' },
            position: { x: 200, y: 0 },
            type: 'compilationNode',
          },
        ],
        edges: [
          {
            id: 'e1',
            source: 'File',
            sourceHandle: 'start',
            target: 'Compiler:general',
            targetHandle: 'end',
          },
        ],
      },
    } as any;

    const nodes = buildPipelineOperatorNodes(fileDsl);
    expect(nodes.map((node) => node.data.operatorId)).toEqual([
      'Compiler:general',
    ]);
    expect(nodes[0].data.form.builtin_compiler_id).toBe('memory_facts');
  });
});

describe('TableChunker operator bridge', () => {
  it('defaults rows_per_chunk to 1 and round-trips custom values', () => {
    expect(getOperatorType('TableChunker:FastFoxesJump')).toBe('TableChunker');

    const defaulted = mergePipelineOperatorForm('TableChunker', undefined, {});
    expect(defaulted.rows_per_chunk).toBe(1);

    const form = transformApiConfigToForm('TableChunker', {
      rows_per_chunk: 5,
    });
    expect(form.rows_per_chunk).toBe(5);

    const api = transformFormConfigToApi('TableChunker', {
      outputs: { chunks: { type: 'Array<Object>', value: [] } },
      ...form,
    });
    expect(api).toEqual({ rows_per_chunk: 5 });
  });
});

describe('TokenChunker media windows', () => {
  it('inherits template windows and delimiters on partial overrides', () => {
    const node = buildOperatorNode(
      {
        id: 'TokenChunker:test',
        data: {
          form: {
            table_context_size: 128,
            image_context_size: 32,
            delimiters: [{ value: '##' }],
          },
        },
      } as any,
      { 'TokenChunker:test': { image_context_size: 0 } },
    );
    expect(node.data.form).toMatchObject({
      table_context_size: 128,
      image_context_size: 0,
      delimiters: [{ value: '##' }],
    });
  });
  it('loads a single saved context window only when each field is absent', () => {
    expect(
      mergePipelineOperatorForm('TokenChunker', undefined, {
        image_table_context_window: 24,
        image_context_size: 0,
      }),
    ).toMatchObject({ table_context_size: 24, image_context_size: 0 });
  });
  it.each([
    [128, 32],
    [0, 32],
    [128, 0],
  ])('keeps independent values %i/%i', (table, image) => {
    const form = transformApiConfigToForm('TokenChunker', {
      image_table_context_window: 90,
      table_context_size: table,
      image_context_size: image,
    });
    expect(form).not.toHaveProperty('image_table_context_window');
    expect(transformFormConfigToApi('TokenChunker', form)).toMatchObject({
      table_context_size: table,
      image_context_size: image,
    });
  });
});

describe('buildOperatorNode and mergePipelineOperatorForm parser setup preservation', () => {
  const audioNode = {
    id: 'Parser:SongsFillAir',
    data: {
      label: 'Parser',
      form: {
        setups: [{ fileFormat: 'audio', vlm: { llm_id: '' } }],
      },
    },
  } as any;

  const tableNode = {
    id: 'Parser:HipSignsRhyme',
    data: {
      label: 'Parser',
      form: {
        setups: [
          {
            fileFormat: 'spreadsheet',
            parse_method: 'DeepDOC',
            column_mode: 'auto',
          },
          { fileFormat: 'text&code' },
        ],
      },
    },
  } as any;

  it('keeps template setups when parser_config is non-empty but lacks the Parser operator', () => {
    const node = buildOperatorNode(audioNode, {
      'Extractor:AutoExtractDefault': { keywords: { top_n: 5 } },
      raptor: { use_raptor: false },
    });
    const setups = (node.data as Record<string, any>).form.setups;
    expect(setups.map((s: any) => s.fileFormat)).toEqual(['audio']);
  });

  it('keeps missing template families when Parser overrides are sparse without resurrecting cleared fields', () => {
    const node = buildOperatorNode(tableNode, {
      'Parser:HipSignsRhyme': {
        spreadsheet: { parse_method: 'DeepDOC', column_mode: 'manual' },
      },
    });
    const setups = (node.data as Record<string, any>).form.setups;
    expect(setups.map((s: any) => s.fileFormat)).toEqual([
      'spreadsheet',
      'text&code',
    ]);
    expect(setups[0]).toEqual({
      fileFormat: 'spreadsheet',
      parse_method: 'DeepDOC',
      column_mode: 'manual',
    });
  });

  it('falls back to baseline setups only when values.setups is empty and honors explicit edits/removals', () => {
    const nodeForm = {
      enable_vision_enhancement: false,
      vlm: { llm_id: '' },
      setups: [
        {
          fileFormat: 'pdf',
          parse_method: 'MinerU',
          mineru_lang: 'English',
        },
        { fileFormat: 'text&code' },
      ],
    };

    const withoutSetups = mergePipelineOperatorForm(
      'Parser:HipSignsRhyme',
      nodeForm,
      {
        enable_vision_enhancement: true,
      },
    );
    expect(withoutSetups.setups.map((s: any) => s.fileFormat)).toEqual([
      'pdf',
      'text&code',
    ]);

    const afterRemovingAndEditing = mergePipelineOperatorForm(
      'Parser:HipSignsRhyme',
      nodeForm,
      {
        setups: [{ fileFormat: 'pdf', parse_method: 'DeepDOC' }],
      },
    );
    expect(
      afterRemovingAndEditing.setups.map((s: any) => s.fileFormat),
    ).toEqual(['pdf']);
    expect(afterRemovingAndEditing.setups[0]).toEqual({
      fileFormat: 'pdf',
      parse_method: 'DeepDOC',
    });
    expect(afterRemovingAndEditing.setups[0]).not.toHaveProperty('mineru_lang');
  });
});
