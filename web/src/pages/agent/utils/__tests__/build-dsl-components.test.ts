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

// Regression tests for buildDslComponentsByGraph's per-operator param
// transforms. Focus: ManualChunker must serialize the form (rules /
// hierarchyGroup) into the backend params shape (levels / numeric hierarchy)
// — the same contract the Manual template's obj.params bakes in and
// manual.go consumes. Each method's rules/hierarchy value/token cap are
// additionally kept under their own split keys (hierarchyRules/groupRules/
// hierarchyHierarchy/hierarchyGroup/hierarchyChunkTokenCap/
// groupChunkTokenCap) so the stored config stays independent of the active
// method; the backend reads only levels/hierarchy and ignores the rest.

import { NodeHandleId, Operator } from '../../constant';
import { buildDslComponentsByGraph } from '../../utils';

it('keeps ordered flow edges separate from agent tools, sub-agents and exceptions', () => {
  const agent = {
    id: 'Agent:main',
    position: { x: 0, y: 0 },
    data: { label: Operator.Agent, name: 'Main', form: { tools: [] } },
  };
  const message = {
    id: 'Message:reply',
    position: { x: 1, y: 0 },
    data: { label: Operator.Message, name: 'Reply' },
  };
  const components = buildDslComponentsByGraph(
    [agent, message],
    [
      { id: 'in', source: 'Begin:start', target: agent.id },
      { id: 'tool', source: agent.id, target: 'Tool:lookup' },
      { id: 'reply', source: agent.id, target: message.id },
      {
        id: 'child',
        source: agent.id,
        target: 'Agent:child',
        targetHandle: NodeHandleId.AgentTop,
      },
      {
        id: 'error',
        source: agent.id,
        target: 'Message:error',
        sourceHandle: NodeHandleId.AgentException,
      },
      { id: 'next', source: agent.id, target: 'Agent:next' },
      { id: 'reply-again', source: agent.id, target: message.id },
      { id: 'other', source: message.id, target: 'Tool:other' },
    ],
    {},
  );

  expect(components[agent.id].upstream).toEqual(['Begin:start']);
  expect(components[agent.id].downstream).toEqual([
    message.id,
    'Agent:next',
    message.id,
  ]);
  expect(components[agent.id].obj.params.exception_goto).toEqual([
    'Message:error',
  ]);
  expect(components[message.id].upstream).toEqual([agent.id, agent.id]);
  expect(components[message.id].downstream).toEqual(['Tool:other']);
});

describe('buildDslComponentsByGraph ManualChunker params', () => {
  const manualChunkerNode = {
    id: 'ManualChunker:TestId',
    type: 'chunkerNode',
    position: { x: 0, y: 0 },
    data: {
      label: Operator.ManualChunker,
      name: 'Manual Chunker',
      form: {
        method: 'group',
        hierarchyHierarchy: '0',
        hierarchyGroup: '3',
        hierarchyRules: [{ levels: [{ expression: '^#[^#]' }] }],
        groupRules: [
          { levels: [{ expression: '第[0-9]+章' }] },
          { levels: [{ expression: '第[0-9]+节' }] },
        ],
        // Legacy field baked into the Manual template's node form; must not
        // leak into the serialized params (levels already carries it).
        rules: [{ levels: [{ expression: '^#[^#]' }] }],
        include_heading_content: true,
        root_chunk_as_heading: true,
        // The manual chunker ignores the token cap, so neither the legacy
        // shared key nor the per-method split keys may leak into the params.
        chunk_token_cap: 512,
        hierarchyChunkTokenCap: 512,
        groupChunkTokenCap: 512,
        outputs: { chunks: { type: 'Array<Object>', value: [] } },
      },
    },
  } as any;

  it('converts the form shape into the backend params shape', () => {
    const components = buildDslComponentsByGraph(
      [manualChunkerNode],
      [],
      {},
    ) as any;

    const params = components['ManualChunker:TestId'].obj.params;

    expect(params.hierarchy).toBe(3);
    expect(params.levels).toEqual([['第[0-9]+章'], ['第[0-9]+节']]);
    // The per-method split fields persist alongside the shared
    // levels/hierarchy keys so Hierarchy and Group configs stay independent.
    expect(params.hierarchyRules).toEqual([
      { levels: [{ expression: '^#[^#]' }] },
    ]);
    expect(params.groupRules).toEqual([
      { levels: [{ expression: '第[0-9]+章' }] },
      { levels: [{ expression: '第[0-9]+节' }] },
    ]);
    expect(params.hierarchyHierarchy).toBe('0');
    expect(params.hierarchyGroup).toBe('3');
    // The legacy pre-split rules field must not leak (levels carries it).
    expect(params.rules).toBeUndefined();
    expect(params.chunk_token_cap).toBeUndefined();
    expect(params.hierarchyChunkTokenCap).toBeUndefined();
    expect(params.groupChunkTokenCap).toBeUndefined();
    // include_heading_content is stripped before the transform but the
    // transform unconditionally re-adds it as false — the backend
    // (manual.go) pins method=group and ignores it either way.
    expect(params.include_heading_content).toBe(false);
  });

  it('keeps wire-format fields such as outputs and method', () => {
    const components = buildDslComponentsByGraph(
      [manualChunkerNode],
      [],
      {},
    ) as any;

    const params = components['ManualChunker:TestId'].obj.params;

    expect(params.method).toBe('group');
    expect(params.outputs).toEqual({
      chunks: { type: 'Array<Object>', value: [] },
    });
  });
});

describe('buildDslComponentsByGraph DataOperations params', () => {
  it('flattens form rows into the backend string-array shape', () => {
    const node = {
      id: 'DataOperations:TestId',
      type: 'dataOperationsNode',
      position: { x: 0, y: 0 },
      data: {
        label: Operator.DataOperations,
        name: 'Data Operations',
        form: {
          query: [{ input: 'Begin:query' }, { input: 'Parser:result' }],
          select_keys: [{ name: 'title' }, { name: 'content' }],
          remove_keys: [{ name: 'secret' }],
        },
      },
    } as any;

    const components = buildDslComponentsByGraph([node], [], {}) as any;
    const params = components['DataOperations:TestId'].obj.params;

    expect(params.query).toEqual(['Begin:query', 'Parser:result']);
    expect(params.select_keys).toEqual(['title', 'content']);
    expect(params.remove_keys).toEqual(['secret']);
  });
});

describe('buildDslComponentsByGraph Categorize inferred metadata', () => {
  const buildCategorizeParams = (
    form: Record<string, unknown>,
    edges: Array<Record<string, unknown>> = [],
  ) => {
    const node = {
      id: 'Categorize:TestId',
      type: 'categorizeNode',
      position: { x: 0, y: 0 },
      data: {
        label: Operator.Categorize,
        name: 'Categorize',
        form,
      },
    } as any;
    const components = buildDslComponentsByGraph(
      [node],
      edges as any,
      {},
    ) as any;
    return components['Categorize:TestId'].obj.params;
  };

  it('syncs inferred categories and default with edited items and keeps fallback out', () => {
    const params = buildCategorizeParams(
      {
        items: [
          { name: 'A renamed', uuid: 'u-a', examples: [] },
          { name: 'B added', uuid: 'u-b', examples: [] },
          { name: 'Other renamed', uuid: 'u-other', examples: [] },
        ],
        categories: ['A'],
        default_category: 'Other',
        __normalize_meta: {
          categoriesInferred: true,
          fallbackUuids: ['u-other'],
          defaultUuid: 'u-other',
        },
      },
      [
        {
          source: 'Categorize:TestId',
          sourceHandle: 'u-a',
          target: 'a',
        },
        {
          source: 'Categorize:TestId',
          sourceHandle: 'u-other',
          target: 'b',
        },
      ],
    );

    expect(params.categories).toEqual(['A renamed', 'B added']);
    expect(params.default_category).toEqual('Other renamed');
    expect(params.__normalize_meta).toEqual({
      categoriesInferred: true,
      fallbackUuids: ['u-other'],
      defaultUuid: 'u-other',
    });
    expect(params.category_description['A renamed'].to).toEqual(['a']);
    expect(params.category_description['Other renamed'].to).toEqual(['b']);
  });

  it('drops an inferred default when its item is removed and preserves explicit categories', () => {
    const params = buildCategorizeParams({
      items: [{ name: 'A', uuid: 'u-a', examples: [] }],
      categories: ['A', 'Explicit extra'],
      default_category: 'Other',
      __normalize_meta: {
        categoriesInferred: false,
        fallbackUuids: ['u-other'],
        defaultUuid: 'u-other',
      },
    });

    expect(params.categories).toEqual(['A', 'Explicit extra']);
    expect(params.default_category).toBeUndefined();
    expect(params.__normalize_meta).toEqual({
      categoriesInferred: false,
      fallbackUuids: ['u-other'],
      defaultUuid: 'u-other',
    });
  });

  it('ignores malformed marker fields without throwing', () => {
    const params = buildCategorizeParams({
      items: [
        { name: 'A', uuid: 'u-a', examples: [] },
        { name: 'B', uuid: 'u-b', examples: [] },
      ],
      categories: ['A', 'B'],
      default_category: 'A',
      __normalize_meta: {
        categoriesInferred: true,
        fallbackUuids: 'not-an-array',
        defaultUuid: 42,
      },
    });

    expect(params.categories).toEqual(['A', 'B']);
    expect(params.default_category).toEqual('A');
  });
});

describe('buildDslComponentsByGraph Begin webhook params', () => {
  const buildBeginNode = (security: Record<string, unknown>) =>
    ({
      id: 'begin',
      type: 'beginNode',
      position: { x: 0, y: 0 },
      data: {
        label: Operator.Begin,
        name: 'begin',
        form: {
          mode: 'Webhook',
          security,
          schema: {},
          response: { status: 200 },
        },
      },
    }) as any;

  it('serializes a security block without ip_whitelist as an empty list', () => {
    // Switching the Begin mode initializes security.auth_type and rate-limit
    // fields but not ip_whitelist; serializing must not throw before the save
    // request is issued.
    const components = buildDslComponentsByGraph(
      [buildBeginNode({ auth_type: 'basic' })],
      [],
      {},
    ) as any;

    const params = components.begin.obj.params;

    expect(params.security.ip_whitelist).toEqual([]);
  });

  it('serializes a JWT security block without required_claims as an empty list', () => {
    const components = buildDslComponentsByGraph(
      [buildBeginNode({ auth_type: 'jwt', jwt: { algorithm: 'HS256' } })],
      [],
      {},
    ) as any;

    const params = components.begin.obj.params;

    expect(params.security.jwt.required_claims).toEqual([]);
  });
});
