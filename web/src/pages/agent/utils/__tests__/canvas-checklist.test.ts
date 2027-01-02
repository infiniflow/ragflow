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

import { Edge } from '@xyflow/react';
import {
  CanvasChecklistInputs,
  CanvasIssueType,
  collectCanvasIssues,
} from '../canvas-checklist';

const makeNode = (
  id: string,
  label: string,
  form: Record<string, any> = {},
  extra: Record<string, any> = {},
) =>
  ({
    id,
    data: { label, name: id, form },
    ...extra,
  }) as any;

const makeEdge = (source: string, target: string, sourceHandle?: string) =>
  ({ id: `${source}->${target}`, source, target, sourceHandle }) as Edge;

const collect = (
  overrides: Partial<CanvasChecklistInputs> & {
    nodes: CanvasChecklistInputs['nodes'];
  },
) =>
  collectCanvasIssues({
    edges: [],
    editedNodeFormIds: [],
    ...overrides,
  });

/** Collects the issues of an Agent that lists `tool` on its Tool node. */
function collectWithAgentTool(
  tool: Record<string, unknown>,
  toolParams?: Record<string, unknown>,
) {
  const agent = makeNode('Agent:a1', 'Agent', {
    llm_id: 'model-1',
    tools: [tool],
    tool_params: toolParams,
  });
  return collect({
    nodes: [agent, makeNode('Tool:t1', 'Tool')],
    edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
  });
}

describe('collectCanvasIssues: orphan steps', () => {
  it('flags a node with no incident edges', () => {
    const issues = collect({
      nodes: [makeNode('Parser:p1', 'Parser', { setups: [{}] })],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Parser:p1',
        type: CanvasIssueType.Orphan,
        messageKey: 'flow.issueNotConnected',
      }),
    );
  });

  it('treats any edge — including tool edges — as a connection', () => {
    const issues = collect({
      nodes: [
        makeNode('Agent:a1', 'Agent', { llm_id: 'model-1', tools: [] }),
        makeNode('Tool:t1', 'Tool'),
      ],
      edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
    });

    expect(
      issues.filter((x) => x.type === CanvasIssueType.Orphan),
    ).toHaveLength(0);
  });

  it.each([
    ['begin', 'Begin'],
    ['Note:n1', 'Note'],
    ['Placeholder:p1', 'Placeholder'],
    ['IterationItem:i1', 'IterationItem'],
    ['LoopItem:l1', 'LoopItem'],
    ['ExitLoop:e1', 'ExitLoop'],
  ])('exempts structural node %s', (id, label) => {
    const issues = collect({ nodes: [makeNode(id, label)] });

    expect(
      issues.some((x) => x.nodeId === id && x.type === CanvasIssueType.Orphan),
    ).toBe(false);
  });

  it('flags a pipeline File node without downstream', () => {
    const issues = collect({ nodes: [makeNode('File', 'File', {})] });

    expect(issues).toContainEqual(
      expect.objectContaining({ nodeId: 'File', type: CanvasIssueType.Orphan }),
    );
  });

  it('flags pipeline node groups wired to each other but detached from File', () => {
    const issues = collect({
      nodes: [
        makeNode('File', 'File'),
        makeNode('Parser:p1', 'Parser'),
        makeNode('Chunker:c1', 'TokenChunker'),
        makeNode('Compiler:cp1', 'Compiler'),
        makeNode('Indexer:i1', 'Indexer'),
        makeNode('Extractor:e1', 'Extractor'),
        makeNode('Extractor:e2', 'Extractor'),
      ],
      edges: [
        makeEdge('File', 'Parser:p1'),
        makeEdge('Parser:p1', 'Chunker:c1'),
        makeEdge('Compiler:cp1', 'Indexer:i1'),
        makeEdge('Extractor:e1', 'Extractor:e2'),
      ],
    });

    const orphans = issues
      .filter((x) => x.type === CanvasIssueType.Orphan)
      .map((x) => x.nodeId);
    expect(orphans).toEqual(
      expect.arrayContaining([
        'Compiler:cp1',
        'Indexer:i1',
        'Extractor:e1',
        'Extractor:e2',
      ]),
    );
    expect(orphans).not.toContain('File');
    expect(orphans).not.toContain('Parser:p1');
    expect(orphans).not.toContain('Chunker:c1');
  });

  it('flags no orphan on a fully connected pipeline', () => {
    const issues = collect({
      nodes: [
        makeNode('File', 'File'),
        makeNode('Parser:p1', 'Parser'),
        makeNode('Chunker:c1', 'TokenChunker'),
        makeNode('Indexer:i1', 'Indexer'),
      ],
      edges: [
        makeEdge('File', 'Parser:p1'),
        makeEdge('Parser:p1', 'Chunker:c1'),
        makeEdge('Chunker:c1', 'Indexer:i1'),
      ],
    });

    expect(
      issues.filter((x) => x.type === CanvasIssueType.Orphan),
    ).toHaveLength(0);
  });
});

describe('collectCanvasIssues: dangling variable references', () => {
  const retrievalNode = () =>
    makeNode('Retrieval:r1', 'Retrieval', {
      retrieval_from: 'dataset',
      dataset_ids: ['kb-1'],
      outputs: { formalized_content: { type: 'string' } },
    });

  it('accepts a reference to a connected upstream output', () => {
    const issues = collect({
      nodes: [
        retrievalNode(),
        makeNode('Message:m1', 'Message', {
          content: ['{Retrieval:r1@formalized_content}'],
        }),
      ],
      edges: [makeEdge('Retrieval:r1', 'Message:m1')],
    });

    expect(
      issues.filter((x) => x.type === CanvasIssueType.InvalidVariable),
    ).toHaveLength(0);
  });

  it('flags the reference once the connecting edge is removed', () => {
    const issues = collect({
      nodes: [
        retrievalNode(),
        makeNode('Message:m1', 'Message', {
          content: ['{Retrieval:r1@formalized_content}'],
        }),
      ],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Message:m1',
        type: CanvasIssueType.InvalidVariable,
        messageKey: 'flow.issueVariableInvalid',
        messageParams: { variable: 'Retrieval:r1@formalized_content' },
      }),
    );
  });

  it('flags a reference whose target node was deleted', () => {
    const issues = collect({
      nodes: [
        makeNode('Message:m1', 'Message', {
          content: ['{Retrieval:gone@formalized_content}'],
        }),
      ],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Message:m1',
        type: CanvasIssueType.InvalidVariable,
        messageParams: { variable: 'Retrieval:gone@formalized_content' },
      }),
    );
  });

  it('flags a reference whose output key no longer exists', () => {
    const renamed = retrievalNode();
    renamed.data.form.outputs = { json: { type: 'object' } };
    const issues = collect({
      nodes: [
        renamed,
        makeNode('Message:m1', 'Message', {
          content: ['{Retrieval:r1@formalized_content}'],
        }),
      ],
      edges: [makeEdge('Retrieval:r1', 'Message:m1')],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Message:m1',
        type: CanvasIssueType.InvalidVariable,
      }),
    );
  });

  it('skips the output-key check for nodes declaring no outputs (Message)', () => {
    const issues = collect({
      nodes: [
        makeNode('Message:m1', 'Message', { content: ['hello'] }),
        makeNode('Message:m2', 'Message', {
          content: ['{Message:m1@content}'],
        }),
      ],
      edges: [makeEdge('Message:m1', 'Message:m2')],
    });

    expect(
      issues.filter((x) => x.type === CanvasIssueType.InvalidVariable),
    ).toHaveLength(0);
  });

  it('reports a duplicated dangling reference only once per node', () => {
    const issues = collect({
      nodes: [
        makeNode('Message:m1', 'Message', {
          content: ['{Retrieval:gone@x}', 'again {Retrieval:gone@x}'],
        }),
      ],
    });

    expect(
      issues.filter(
        (x) =>
          x.type === CanvasIssueType.InvalidVariable &&
          x.messageParams?.variable === 'Retrieval:gone@x',
      ),
    ).toHaveLength(1);
  });

  it('detects bare whole-string references such as switch cpn_id', () => {
    const issues = collect({
      nodes: [
        retrievalNode(),
        makeNode('Switch:s1', 'Switch', {
          conditions: [{ cpn_id: 'Retrieval:r1@formalized_content' }],
        }),
      ],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Switch:s1',
        type: CanvasIssueType.InvalidVariable,
        messageParams: { variable: 'Retrieval:r1@formalized_content' },
      }),
    );
  });

  it('ignores brace-like text inside the Code code field', () => {
    const issues = collect({
      nodes: [
        makeNode('CodeExec:c1', 'CodeExec', {
          code: 'print("{Retrieval:gone@x}")',
          outputs: { result: { type: 'string' } },
        }),
      ],
    });

    expect(
      issues.filter((x) => x.type === CanvasIssueType.InvalidVariable),
    ).toHaveLength(0);
  });

  it('never scans password fields for references', () => {
    const issues = collect({
      nodes: [
        makeNode('ExeSQL:e1', 'ExeSQL', { password: 'user:p@ss' }),
        makeNode('Message:m1', 'Message', { content: ['hi'] }),
      ],
      edges: [makeEdge('ExeSQL:e1', 'Message:m1')],
    });

    expect(
      issues.filter((x) => x.type === CanvasIssueType.InvalidVariable),
    ).toHaveLength(0);
  });
});

describe('collectCanvasIssues: begin/sys/env references', () => {
  const beginNode = () =>
    makeNode('begin', 'Begin', { inputs: { query: { type: 'line' } } });

  it('accepts an existing begin input and flags a deleted one', () => {
    const issues = collect({
      nodes: [
        beginNode(),
        makeNode('Message:m1', 'Message', {
          content: ['{begin@query} {begin@removed}'],
        }),
      ],
      edges: [makeEdge('begin', 'Message:m1')],
    });

    const invalidVariables = issues
      .filter((x) => x.type === CanvasIssueType.InvalidVariable)
      .map((x) => x.messageParams?.variable);
    expect(invalidVariables).toEqual(['begin@removed']);
  });

  it('treats sys.* globals as always resolvable', () => {
    const issues = collect({
      nodes: [makeNode('Message:m1', 'Message', { content: ['{sys.query}'] })],
    });

    expect(
      issues.filter((x) => x.type === CanvasIssueType.InvalidVariable),
    ).toHaveLength(0);
  });

  it('flags a deleted conversation variable, but only once variables loaded', () => {
    const messageNode = makeNode('Message:m1', 'Message', {
      content: ['{env.token}'],
    });

    const valid = collect({ nodes: [messageNode], variables: { token: {} } });
    const invalid = collect({ nodes: [messageNode], variables: {} });
    const unsettled = collect({ nodes: [messageNode] });

    expect(
      valid.filter((x) => x.type === CanvasIssueType.InvalidVariable),
    ).toHaveLength(0);
    expect(invalid).toContainEqual(
      expect.objectContaining({
        type: CanvasIssueType.InvalidVariable,
        messageParams: { variable: 'env.token' },
      }),
    );
    expect(
      unsettled.filter((x) => x.type === CanvasIssueType.InvalidVariable),
    ).toHaveLength(0);
  });
});

describe('collectCanvasIssues: iteration/loop children references', () => {
  it('lets a Loop child reference the parent outputs', () => {
    const issues = collect({
      nodes: [
        makeNode('Loop:p1', 'Loop', { outputs: { content: {} } }),
        makeNode('LoopItem:s1', 'LoopItem', {}, { parentId: 'Loop:p1' }),
        makeNode(
          'Message:m1',
          'Message',
          { content: ['{Loop:p1@content}'] },
          { parentId: 'Loop:p1' },
        ),
      ],
      edges: [makeEdge('LoopItem:s1', 'Message:m1')],
    });

    expect(
      issues.filter((x) => x.type === CanvasIssueType.InvalidVariable),
    ).toHaveLength(0);
  });

  it('lets an Iteration child reference the parent upstream', () => {
    const issues = collect({
      nodes: [
        makeNode('File', 'File', {}),
        makeNode('Iteration:p1', 'Iteration', { outputs: {} }),
        makeNode(
          'IterationItem:s1',
          'IterationItem',
          {},
          { parentId: 'Iteration:p1' },
        ),
        makeNode(
          'Message:m1',
          'Message',
          { content: ['{File@result}'] },
          { parentId: 'Iteration:p1' },
        ),
      ],
      edges: [
        makeEdge('File', 'Iteration:p1'),
        makeEdge('IterationItem:s1', 'Message:m1'),
      ],
    });

    expect(
      issues.filter((x) => x.type === CanvasIssueType.InvalidVariable),
    ).toHaveLength(0);
  });

  it('lets a Loop reference its own variables and child outputs', () => {
    const issues = collect({
      nodes: [
        makeNode('Loop:p1', 'Loop', {
          loop_termination_condition: [
            { variable: 'UserFillUp:u1@value', operator: 'is', value: '1' },
            { variable: 'Loop:p1@count', operator: '≥', value: 3 },
          ],
          outputs: { count: { type: 'number' } },
        }),
        makeNode(
          'UserFillUp:u1',
          'UserFillUp',
          { outputs: { value: { type: 'string' } } },
          { parentId: 'Loop:p1' },
        ),
      ],
      edges: [makeEdge('Loop:p1', 'Message:m1')],
    });

    expect(
      issues.filter((x) => x.type === CanvasIssueType.InvalidVariable),
    ).toHaveLength(0);
  });

  it('lets an Iteration reference child outputs in its output map', () => {
    const issues = collect({
      nodes: [
        makeNode('Iteration:p1', 'Iteration', {
          outputs: {
            merged: { ref: 'StringTransform:s1@result' },
          },
        }),
        makeNode(
          'StringTransform:s1',
          'StringTransform',
          { outputs: { result: { type: 'string' } } },
          { parentId: 'Iteration:p1' },
        ),
      ],
      edges: [makeEdge('Iteration:p1', 'Message:m1')],
    });

    expect(
      issues.filter((x) => x.type === CanvasIssueType.InvalidVariable),
    ).toHaveLength(0);
  });

  it('flags an Iteration referencing the per-item IterationStart outputs', () => {
    const issues = collect({
      nodes: [
        makeNode('Iteration:p1', 'Iteration', {
          outputs: {
            merged: { ref: 'IterationStart:s1@item' },
          },
        }),
        makeNode(
          'IterationStart:s1',
          'IterationItem',
          { outputs: { item: { type: 'unknown' } } },
          { parentId: 'Iteration:p1' },
        ),
      ],
      edges: [makeEdge('Iteration:p1', 'Message:m1')],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Iteration:p1',
        type: CanvasIssueType.InvalidVariable,
        messageParams: { variable: 'IterationStart:s1@item' },
      }),
    );
  });

  it('still flags an outsider referencing a container child', () => {
    const issues = collect({
      nodes: [
        makeNode('Loop:p1', 'Loop', { outputs: {} }),
        makeNode(
          'UserFillUp:u1',
          'UserFillUp',
          { outputs: { value: { type: 'string' } } },
          { parentId: 'Loop:p1' },
        ),
        makeNode('Message:m1', 'Message', {
          content: ['{UserFillUp:u1@value}'],
        }),
      ],
      edges: [makeEdge('Loop:p1', 'Message:m1')],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Message:m1',
        type: CanvasIssueType.InvalidVariable,
        messageParams: { variable: 'UserFillUp:u1@value' },
      }),
    );
  });
});

describe('collectCanvasIssues: missing required fields', () => {
  it('flags an empty Message', () => {
    const issues = collect({
      nodes: [makeNode('Message:m1', 'Message', { content: [''] })],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Message:m1',
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.messageMsg',
      }),
    );
  });

  describe('Invoke URL', () => {
    const invokeNode = (url: unknown) =>
      makeNode('Invoke:i1', 'Invoke', { url });

    it('flags an Invoke node without a URL', () => {
      for (const url of [undefined, '', '   ']) {
        const issues = collect({ nodes: [invokeNode(url)] });

        expect(issues).toContainEqual(
          expect.objectContaining({
            nodeId: 'Invoke:i1',
            type: CanvasIssueType.MissingRequired,
            messageKey: 'flow.invokeUrlMissing',
            blocksRun: true,
          }),
        );
      }
    });

    it('flags an Invoke node whose URL is not an http(s) URL', () => {
      for (const url of [
        'api.example.com/posts',
        'ftp://example.com/posts',
        '/api/posts',
        'https://api.example.com/{user id}/posts',
        'https://api.example.com/{user_id',
      ]) {
        const issues = collect({ nodes: [invokeNode(url)] });

        expect(issues).toContainEqual(
          expect.objectContaining({
            nodeId: 'Invoke:i1',
            messageKey: 'flow.invokeUrlInvalid',
            blocksRun: true,
          }),
        );
      }
    });

    it('accepts http(s) URLs and URLs with variable placeholders', () => {
      for (const url of [
        ' https://api.example.com/posts ',
        'https://api.example.com/{user_id}/posts',
        'http://{host}/api',
        '{begin@url}',
      ]) {
        const issues = collect({ nodes: [invokeNode(url)] });

        expect(
          issues.some((x) => x.messageKey.startsWith('flow.invokeUrl')),
        ).toBe(false);
      }
    });
  });

  it('flags a Retrieval node without dataset or memory binding', () => {
    const datasetIssues = collect({
      nodes: [
        makeNode('Retrieval:r1', 'Retrieval', {
          retrieval_from: 'dataset',
          dataset_ids: [],
        }),
      ],
    });
    const memoryIssues = collect({
      nodes: [
        makeNode('Retrieval:r2', 'Retrieval', {
          retrieval_from: 'memory',
          memory_ids: [],
        }),
      ],
    });

    expect(datasetIssues).toContainEqual(
      expect.objectContaining({ messageKey: 'flow.retrievalDatasetMissing' }),
    );
    expect(memoryIssues).toContainEqual(
      expect.objectContaining({ messageKey: 'flow.retrievalMemoryMissing' }),
    );
  });

  // Switching the source to memories writes no `memory_ids` key until a
  // memory is picked, so the unbound node round-trips without it.
  it('flags a Retrieval node whose binding key is absent', () => {
    const datasetIssues = collect({
      nodes: [
        makeNode('Retrieval:r1', 'Retrieval', { retrieval_from: 'dataset' }),
      ],
    });
    const memoryIssues = collect({
      nodes: [
        makeNode('Retrieval:r2', 'Retrieval', { retrieval_from: 'memory' }),
      ],
    });

    expect(datasetIssues).toContainEqual(
      expect.objectContaining({ messageKey: 'flow.retrievalDatasetMissing' }),
    );
    expect(memoryIssues).toContainEqual(
      expect.objectContaining({ messageKey: 'flow.retrievalMemoryMissing' }),
    );
  });

  it('treats a Retrieval node without retrieval_from as a dataset node', () => {
    const emptyIssues = collect({
      nodes: [makeNode('Retrieval:r1', 'Retrieval', {})],
    });
    const legacyIssues = collect({
      nodes: [makeNode('Retrieval:r2', 'Retrieval', { kb_ids: ['kb-1'] })],
    });
    const memoryIssues = collect({
      nodes: [makeNode('Retrieval:r3', 'Retrieval', { memory_ids: ['mem-1'] })],
    });

    expect(emptyIssues).toContainEqual(
      expect.objectContaining({ messageKey: 'flow.retrievalDatasetMissing' }),
    );
    // A legacy `kb_ids` binding counts as bound; a legacy memory binding is
    // read as a memory source instead of an empty dataset.
    expect(
      legacyIssues.filter((x) => x.messageKey.startsWith('flow.retrieval')),
    ).toHaveLength(0);
    expect(
      memoryIssues.filter((x) => x.messageKey.startsWith('flow.retrieval')),
    ).toHaveLength(0);
  });

  it('flags an Agent node without a model', () => {
    const issues = collect({
      nodes: [makeNode('Agent:a1', 'Agent', { llm_id: '' })],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Agent:a1',
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.agentModelMissing',
      }),
    );
  });

  it('flags an Extractor node without a model', () => {
    const issues = collect({
      nodes: [makeNode('Extractor:e1', 'Extractor', { llm_id: '' })],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Extractor:e1',
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.extractorModelMissing',
      }),
    );
  });

  it('flags an invalid Parser form only after the node was edited', () => {
    const parserNode = makeNode('Parser:p1', 'Parser', { setups: [] });
    const connected = [makeEdge('File', 'Parser:p1')];
    const fileNode = makeNode('File', 'File', {});

    const untouched = collect({
      nodes: [parserNode, fileNode],
      edges: connected,
    });
    const edited = collect({
      nodes: [parserNode, fileNode],
      edges: connected,
      editedNodeFormIds: ['Parser:p1'],
    });

    expect(untouched.some((x) => x.messageKey === 'flow.nodeFormInvalid')).toBe(
      false,
    );
    expect(edited).toContainEqual(
      expect.objectContaining({
        nodeId: 'Parser:p1',
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.nodeFormInvalid',
      }),
    );
  });

  describe('variable assigner rows', () => {
    const fileNode = () => makeNode('File', 'File', {});
    const assignerNode = (variables: Record<string, any>[]) =>
      makeNode('VariableAssigner:v1', 'VariableAssigner', { variables });
    const wire = () => [makeEdge('File', 'VariableAssigner:v1')];
    const edited = ['VariableAssigner:v1'];

    const collectRowIssues = (variables: Record<string, any>[]) =>
      collect({
        nodes: [fileNode(), assignerNode(variables)],
        edges: wire(),
        editedNodeFormIds: edited,
      }).filter(
        (x) =>
          x.nodeId === 'VariableAssigner:v1' &&
          x.messageKey === 'flow.nodeFormInvalid',
      );

    it('flags an incomplete row only after the node was edited', () => {
      const variables = [
        { variable: '', operator: 'overwrite', parameter: '' },
      ];

      const untouched = collect({
        nodes: [fileNode(), assignerNode(variables)],
        edges: wire(),
      });

      expect(
        untouched.some((x) => x.messageKey === 'flow.nodeFormInvalid'),
      ).toBe(false);
      expect(collectRowIssues(variables)).toHaveLength(1);
    });

    it('flags a row with an empty variable or operator', () => {
      expect(
        collectRowIssues([{ operator: 'set', parameter: 'x' }]),
      ).toHaveLength(1);
      expect(
        collectRowIssues([{ variable: 'begin@a', parameter: 'x' }]),
      ).toHaveLength(1);
    });

    it('flags a missing, empty-string or empty-array parameter', () => {
      expect(
        collectRowIssues([{ variable: 'begin@a', operator: 'overwrite' }]),
      ).toHaveLength(1);
      expect(
        collectRowIssues([
          { variable: 'begin@a', operator: 'overwrite', parameter: '' },
        ]),
      ).toHaveLength(1);
      expect(
        collectRowIssues([
          { variable: 'begin@a', operator: 'append', parameter: [] },
        ]),
      ).toHaveLength(1);
    });

    it.each([['clear'], ['remove_first'], ['remove_last']])(
      'skips the parameter check for the parameterless %s operator',
      (operator) => {
        expect(
          collectRowIssues([{ variable: 'begin@a', operator }]),
        ).toHaveLength(0);
      },
    );

    it('treats 0, yes and {} as filled parameters', () => {
      expect(
        collectRowIssues([
          { variable: 'begin@a', operator: '+=', parameter: 0 },
          { variable: 'begin@b', operator: 'set', parameter: 'yes' },
          { variable: 'begin@c', operator: 'set', parameter: '{}' },
        ]),
      ).toHaveLength(0);
    });

    it('accepts a complete row and an empty variables list', () => {
      expect(
        collectRowIssues([
          { variable: 'begin@a', operator: 'set', parameter: 'x' },
        ]),
      ).toHaveLength(0);
      expect(collectRowIssues([])).toHaveLength(0);
    });
  });
});

describe('collectCanvasIssues: stale resources', () => {
  it('flags a Message memory that no longer exists', () => {
    const issues = collect({
      nodes: [
        makeNode('Message:m1', 'Message', {
          content: ['hi'],
          memory_ids: ['mem-gone'],
        }),
      ],
      memoryIds: new Set(['mem-1']),
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Message:m1',
        type: CanvasIssueType.InvalidVariable,
        messageKey: 'flow.memoryUnavailable',
      }),
    );
  });

  it('skips the memory check while the memory list is unsettled', () => {
    const issues = collect({
      nodes: [
        makeNode('Message:m1', 'Message', {
          content: ['hi'],
          memory_ids: ['mem-gone'],
        }),
      ],
    });

    expect(
      issues.filter((x) => x.messageKey === 'flow.memoryUnavailable'),
    ).toHaveLength(0);
  });

  it('flags a deleted model on any node carrying llm_id', () => {
    const issues = collect({
      nodes: [
        makeNode('Categorize:c1', 'Categorize', { llm_id: 'deleted-model' }),
      ],
      modelValidIds: new Set(['other-model']),
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Categorize:c1',
        type: CanvasIssueType.InvalidVariable,
        messageKey: 'common.modelUnavailable',
      }),
    );
  });

  it('accepts a scoring model for Scored Switch while keeping Agent chat-only', () => {
    const issues = collect({
      nodes: [
        makeNode('ScoredSwitch:s1', 'ScoredSwitch', {
          llm_id: 'scoring-model',
        }),
        makeNode('Agent:a1', 'Agent', { llm_id: 'scoring-model' }),
      ],
      modelValidIds: new Set(['chat-model']),
      scoringModelValidIds: new Set(['scoring-model']),
    });

    expect(
      issues.filter((x) => x.messageKey === 'common.modelUnavailable'),
    ).toEqual([
      expect.objectContaining({ nodeId: 'Agent:a1', blocksRun: true }),
    ]);
  });

  it('does not flag Scored Switch while the scoring model list is unsettled', () => {
    const issues = collect({
      nodes: [
        makeNode('ScoredSwitch:s1', 'ScoredSwitch', {
          llm_id: 'scoring-model',
        }),
      ],
      modelValidIds: new Set(['chat-model']),
    });

    expect(
      issues.filter((x) => x.messageKey === 'common.modelUnavailable'),
    ).toHaveLength(0);
  });

  it('accepts a decision model for Categorize while keeping Agent chat-only', () => {
    const issues = collect({
      nodes: [
        makeNode('Categorize:c1', 'Categorize', { llm_id: 'decision-model' }),
        makeNode('Agent:a1', 'Agent', { llm_id: 'decision-model' }),
      ],
      modelValidIds: new Set(['chat-model']),
      categorizeModelValidIds: new Set(['chat-model', 'decision-model']),
    });

    expect(
      issues.filter((x) => x.messageKey === 'common.modelUnavailable'),
    ).toEqual([
      expect.objectContaining({ nodeId: 'Agent:a1', blocksRun: true }),
    ]);
  });

  it('flags a stale dataset on a Retrieval node', () => {
    const issues = collect({
      nodes: [
        makeNode('Retrieval:r1', 'Retrieval', {
          retrieval_from: 'dataset',
          dataset_ids: ['kb-stale'],
        }),
      ],
      staleDatasetIds: new Set(['kb-stale']),
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Retrieval:r1',
        type: CanvasIssueType.InvalidVariable,
        messageKey: 'chat.datasetUnavailable',
      }),
    );
  });
});

describe('collectCanvasIssues: required tool API key', () => {
  it.each([
    [
      'uses the key supplied by the override',
      '',
      { api_key: 'fixture-key' },
      false,
    ],
    ['flags a whitespace override', 'inline-key', { api_key: '  ' }, true],
    [
      'flags a nonempty override without a key',
      'inline-key',
      { url: 'https://example.com' },
      true,
    ],
    ['ignores an empty override', 'inline-key', {}, false],
    ['ignores a non-object override', 'inline-key', ['fixture-key'], false],
  ])('Context.dev %s', (_case, api_key, override, missing) => {
    const issues = collectWithAgentTool(
      {
        component_name: 'ContextDevExtract',
        id: 'tool-context',
        params: { api_key },
      },
      { ' ContextDevExtract ': override },
    );
    expect(
      issues.filter((issue) => issue.messageKey === 'flow.apiKeyMissing'),
    ).toEqual(
      missing
        ? [
            expect.objectContaining({
              nodeId: 'Tool:t1',
              toolId: 'tool-context',
            }),
          ]
        : [],
    );
  });

  it('uses the function lookup key for custom Context.dev records', () => {
    const issues = collectWithAgentTool(
      {
        component_name: 'CustomReader',
        params: { function_name: ' Contextdev_Extract ' },
      },
      {
        customreader: { api_key: '' },
        CONTEXTDEV_EXTRACT: { api_key: 'fixture-key' },
      },
    );
    expect(
      issues.some((issue) => issue.messageKey === 'flow.apiKeyMissing'),
    ).toBe(false);
  });

  it('gives the canonical override precedence for a single Context.dev alias', () => {
    const issues = collectWithAgentTool(
      {
        component_name: 'ContextDevExtract',
        params: { api_key: 'inline-key' },
      },
      {
        contextdevextract: { api_key: 'alias-key' },
        contextdev_extract: { api_key: '' },
      },
    );
    expect(
      issues.some((issue) => issue.messageKey === 'flow.apiKeyMissing'),
    ).toBe(true);
  });

  it('keeps Context.dev settings per entry when both aliases are listed', () => {
    const issues = collect({
      nodes: [
        makeNode('Agent:a1', 'Agent', {
          llm_id: 'model-1',
          tools: [
            {
              component_name: 'ContextDevExtract',
              id: 'tool-alias',
              params: { api_key: 'inline-key' },
            },
            {
              component_name: 'ContextDevExtract',
              id: 'tool-canonical',
              function_name: 'contextdev_extract',
            },
          ],
          tool_params: { contextdev_extract: { api_key: '' } },
        }),
        makeNode('Tool:t1', 'Tool'),
      ],
      edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
    });
    expect(
      issues.filter((issue) => issue.messageKey === 'flow.apiKeyMissing'),
    ).toEqual([expect.objectContaining({ toolId: 'tool-canonical' })]);
  });

  it('does not change the key check for a different registered provider', () => {
    const issues = collectWithAgentTool(
      {
        component_name: 'ScrapeDoExtract',
        function_name: 'contextdev_extract',
      },
      { contextdev_extract: { api_key: 'fixture-key' } },
    );
    expect(
      issues.some((issue) => issue.messageKey === 'flow.apiKeyMissing'),
    ).toBe(true);
  });

  it('does not use a compact alias override for a canonical Context.dev call', () => {
    const issues = collectWithAgentTool(
      { component_name: 'CustomReader', function_name: 'contextdev_extract' },
      { contextdevextract: { api_key: 'unrelated-key' } },
    );
    expect(
      issues.some((issue) => issue.messageKey === 'flow.apiKeyMissing'),
    ).toBe(true);
  });

  it.each([
    ['SofyaSearch', 'SofyaSearch:s1'],
    ['Search1APISearch', 'Search1API:s2'],
    ['SearchApiSearch', 'SearchApiSearch:s5'],
    ['ExaSearch', 'ExaSearch:e1'],
    [' exa ', 'ExaSearch:e2'],
    ['exa_search', 'ExaSearch:e3'],
    ['TinyFishSearch', 'TinyFishSearch:s7'],
    ['OctenSearch', 'OctenSearch:s6'],
    [' octen ', 'OctenSearch:s7'],
    ['GainflowSearch', 'GainflowSearch:g1'],
    [' gainflow ', 'GainflowSearch:g2'],
    ['AutomatioSearch', 'AutomatioSearch:a1'],
    [' automatio_search ', 'AutomatioSearch:a2'],
    ['SerpWizSearch', 'SerpWizSearch:sw1'],
    [' serpwiz ', 'SerpWizSearch:sw2'],
    ['serpwiz_search', 'SerpWizSearch:sw3'],
    [' tinyfish ', 'TinyFishSearch:s8'],
    ['SpecStreamSearch', 'SpecStreamSearch:s3'],
    ['SpecStreamExtract', 'SpecStreamExtract:s4'],
    ['ScrapeDoExtract', 'ScrapeDoExtract:d1'],
    ['ContextDevExtract', 'ContextDevExtract:c1'],
    [' contextdev_extract ', 'ContextDevExtract:c2'],
    [' scrapedo_extract ', 'ScrapeDoExtract:d2'],
    ['PerplexitySearch', 'PerplexitySearch:p1'],
    ['perplexitysearch', 'PerplexitySearch:p2'],
    ['perplexity', 'PerplexitySearch:p3'],
    ['perplexity_search', 'PerplexitySearch:p4'],
    [' PerplexitySearch ', 'PerplexitySearch:p5'],
    [' perplexity ', 'PerplexitySearch:p6'],
  ])('flags a standalone %s node without an API key', (label, id) => {
    const issues = collect({
      nodes: [makeNode(id, label, { api_key: '' })],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: id,
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.apiKeyMissing',
      }),
    );
  });

  it.each([
    ['SofyaSearch'],
    ['TinyFishSearch'],
    ['Search1APISearch'],
    ['SearchApiSearch'],
    ['ExaSearch'],
    ['GainflowSearch'],
    ['AutomatioSearch'],
    ['SerpWizSearch'],
    ['OctenSearch'],
    ['SpecStreamSearch'],
    ['SpecStreamExtract'],
    ['ScrapeDoExtract'],
    ['ContextDevExtract'],
    ['PerplexitySearch'],
  ])('passes a standalone %s node with an API key', (label) => {
    const issues = collect({
      nodes: [makeNode(`${label}:s1`, label, { api_key: 'secret' })],
    });

    expect(
      issues.some(
        (x) =>
          x.type === CanvasIssueType.MissingRequired &&
          x.messageKey === 'flow.apiKeyMissing',
      ),
    ).toBe(false);
  });

  it.each([['OneCLIRequest'], ['onecli'], [' onecli_request ']])(
    'flags an agent-embedded %s tool without a session token on the Tool node',
    (componentName) => {
      const agent = makeNode('Agent:a1', 'Agent', {
        llm_id: 'model-1',
        tools: [
          {
            component_name: componentName,
            id: 'tool-9',
            name: 'OneCLI',
            params: { api_key: '  ', api_url: '' },
          },
        ],
      });

      const issues = collect({
        nodes: [agent, makeNode('Tool:t1', 'Tool')],
        edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
      });

      expect(issues).toContainEqual(
        expect.objectContaining({
          nodeId: 'Tool:t1',
          toolId: 'tool-9',
          nodeName: 'Agent:a1 / OneCLI',
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.apiKeyMissing',
        }),
      );
    },
  );

  it('flags a OneCLI tool built by function_name without a session token', () => {
    const agent = makeNode('Agent:a1', 'Agent', {
      llm_id: 'model-1',
      tools: [
        {
          component_name: 'Bing',
          function_name: 'onecli',
          id: 'tool-9',
          name: 'API call',
          params: { api_key: '' },
        },
      ],
    });

    const issues = collect({
      nodes: [agent, makeNode('Tool:t1', 'Tool')],
      edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        toolId: 'tool-9',
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.apiKeyMissing',
      }),
    );
  });

  it('passes an agent-embedded OneCLI tool that has a session token', () => {
    const agent = makeNode('Agent:a1', 'Agent', {
      llm_id: 'model-1',
      tools: [
        {
          component_name: 'OneCLIRequest',
          id: 'tool-9',
          name: 'OneCLI',
          params: { api_key: 'oc_agent_session-token', api_url: '' },
        },
      ],
    });

    const issues = collect({
      nodes: [agent, makeNode('Tool:t1', 'Tool')],
      edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
    });

    expect(issues.some((x) => x.messageKey === 'flow.apiKeyMissing')).toBe(
      false,
    );
  });

  it.each([['ExaSearch'], ['exa'], ['exasearch'], [' exa_search ']])(
    'flags an agent-embedded %s tool without an API key on the Tool node',
    (componentName) => {
      const agent = makeNode('Agent:a1', 'Agent', {
        llm_id: 'model-1',
        tools: [
          {
            component_name: componentName,
            id: 'tool-exa',
            name: 'Exa',
            params: { api_key: ' ', top_n: 10 },
          },
        ],
      });

      const issues = collect({
        nodes: [agent, makeNode('Tool:t1', 'Tool')],
        edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
      });

      expect(issues).toContainEqual(
        expect.objectContaining({
          nodeId: 'Tool:t1',
          toolId: 'tool-exa',
          nodeName: 'Agent:a1 / Exa',
          operatorLabel: componentName,
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.apiKeyMissing',
        }),
      );
    },
  );

  it.each([
    {
      component_name: 'CustomSearch',
      function_name: 'exa',
      params: {},
      missing: true,
    },
    {
      component_name: 'CustomSearch',
      params: { function_name: 'exa_search' },
      missing: true,
    },
    {
      component_name: 'Retrieval',
      function_name: 'exa',
      params: {},
      missing: false,
    },
    {
      component_name: 'Agent',
      function_name: 'exa',
      params: {},
      missing: false,
    },
  ])(
    'checks the resolved Exa tool for $component_name with $params',
    ({ missing, ...tool }) => {
      const agent = makeNode('Agent:a1', 'Agent', {
        llm_id: 'model-1',
        tools: [tool],
      });
      const issues = collect({ nodes: [agent], edges: [] });
      expect(
        issues.some((issue) => issue.messageKey === 'flow.apiKeyMissing'),
      ).toBe(missing);
    },
  );

  it('blocks a run when an Exa domain list has a blank row', () => {
    const issues = collect({
      nodes: [
        makeNode('ExaSearch:e9', 'ExaSearch', {
          api_key: 'secret',
          include_domains: ['ragflow.io', '  '],
          exclude_domains: [],
        }),
      ],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'ExaSearch:e9',
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.nodeFormInvalid',
        blocksRun: true,
      }),
    );
  });

  it.each([
    ['Sofya', { component_name: 'SofyaSearch' }],
    ['Octen', { component_name: 'OctenSearch' }],
    ['Octen', { component_name: 'octen' }],
    ['Octen', { component_name: 'octensearch' }],
    ['Octen', { component_name: ' octen_search ' }],
    ['Scrape.do', { component_name: 'ScrapeDoExtract' }],
    ['Context.dev', { component_name: 'ContextDevExtract' }],
    [
      'Context.dev',
      { component_name: 'CustomReader', function_name: 'contextdev_extract' },
    ],
    ['Scrape.do', { component_name: 'scrapedoextract' }],
    ['Scrape.do', { component_name: ' scrapedo_extract ' }],
    [
      'Scrape.do',
      { component_name: 'CustomReader', function_name: 'scrapedo_extract' },
    ],
    [
      'Automatio',
      { component_name: 'CustomSearch', function_name: 'automatio_search' },
    ],
  ])(
    'flags an agent-embedded %s tool %j without an API key on the Tool node',
    (name, record) => {
      const tool = { ...record, id: 'tool-4', name, params: { api_key: '' } };

      expect(collectWithAgentTool(tool)).toContainEqual(
        expect.objectContaining({
          nodeId: 'Tool:t1',
          toolId: 'tool-4',
          nodeName: `Agent:a1 / ${name}`,
          operatorLabel: record.component_name,
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.apiKeyMissing',
        }),
      );
    },
  );

  it.each([
    ['GainflowSearch'],
    ['gainflow'],
    ['gainflowsearch'],
    [' gainflow_search '],
  ])(
    'flags an agent-embedded %s tool without an API key on the Tool node',
    (componentName) => {
      const agent = makeNode('Agent:a1', 'Agent', {
        llm_id: 'model-1',
        tools: [
          {
            component_name: componentName,
            id: 'tool-gf',
            name: 'Gainflow',
            params: { api_key: '', top_n: 5 },
          },
        ],
      });

      const issues = collect({
        nodes: [agent, makeNode('Tool:t1', 'Tool')],
        edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
      });

      expect(issues).toContainEqual(
        expect.objectContaining({
          nodeId: 'Tool:t1',
          toolId: 'tool-gf',
          nodeName: 'Agent:a1 / Gainflow',
          operatorLabel: componentName,
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.apiKeyMissing',
        }),
      );
    },
  );

  it('flags embedded SerpWiz aliases when api_key is blank', () => {
    for (const alias of [
      'SerpWizSearch',
      'serpwiz',
      'serpwizsearch',
      ' serpwiz_search ',
    ]) {
      const issues = collect({
        nodes: [
          makeNode('Agent:a1', 'Agent', {
            llm_id: 'model-1',
            tools: [
              {
                component_name: alias,
                id: 'tool-sw',
                name: 'SerpWiz',
                params: { api_key: '', top_n: 10 },
              },
            ],
          }),
          makeNode('Tool:t1', 'Tool'),
        ],
        edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
      });
      expect(issues).toContainEqual(
        expect.objectContaining({
          nodeId: 'Tool:t1',
          toolId: 'tool-sw',
          nodeName: 'Agent:a1 / SerpWiz',
          operatorLabel: alias,
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.apiKeyMissing',
        }),
      );
    }
  });

  it.each([
    ['TinyFishSearch'],
    ['tinyfish'],
    ['tinyfishsearch'],
    [' tinyfish_search '],
  ])(
    'flags an agent-embedded %s tool without an API key on the Tool node',
    (componentName) => {
      const agent = makeNode('Agent:a1', 'Agent', {
        llm_id: 'model-1',
        tools: [
          {
            component_name: componentName,
            id: 'tool-5',
            name: 'TinyFish',
            params: { api_key: '', top_n: 5 },
          },
        ],
      });

      const issues = collect({
        nodes: [agent, makeNode('Tool:t1', 'Tool')],
        edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
      });

      expect(issues).toContainEqual(
        expect.objectContaining({
          nodeId: 'Tool:t1',
          toolId: 'tool-5',
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.apiKeyMissing',
        }),
      );
    },
  );

  it('treats a whitespace-only API key as missing, standalone and embedded', () => {
    const agent = makeNode('Agent:a1', 'Agent', {
      llm_id: 'model-1',
      tools: [
        {
          component_name: 'OctenSearch',
          name: 'Octen',
          id: 'tool-1',
          params: { api_key: '   ', top_n: 5 },
        },
      ],
    });
    const issues = collect({
      nodes: [
        makeNode('OctenSearch:w1', 'OctenSearch', { api_key: '  ' }),
        agent,
        makeNode('Tool:t1', 'Tool'),
      ],
      edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
    });

    const keyIssues = issues.filter(
      (issue) => issue.messageKey === 'flow.apiKeyMissing',
    );
    expect(keyIssues.map((issue) => issue.nodeId).sort()).toEqual([
      'OctenSearch:w1',
      'Tool:t1',
    ]);
  });

  it('flags an agent-embedded tool with no params object at all', () => {
    const agent = makeNode('Agent:a1', 'Agent', {
      llm_id: 'model-1',
      tools: [{ component_name: 'Search1APISearch', id: 'tool-2' }],
    });

    const issues = collect({ nodes: [agent] });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Agent:a1',
        toolId: undefined,
        nodeName: 'Agent:a1 / Search1APISearch',
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.apiKeyMissing',
      }),
    );
  });

  it.each([
    ['perplexity'],
    ['perplexity_search'],
    ['PerplexitySearch'],
    [' PerplexitySearch '],
    [' perplexity '],
  ])(
    'flags an agent-embedded %s tool without an API key on the Tool node',
    (componentName) => {
      const agent = makeNode('Agent:a1', 'Agent', {
        llm_id: 'model-1',
        tools: [
          {
            component_name: componentName,
            id: 'tool-3',
            name: 'Perplexity',
            params: { api_key: '' },
          },
        ],
      });

      const issues = collect({
        nodes: [agent, makeNode('Tool:t1', 'Tool')],
        edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
      });

      expect(issues).toContainEqual(
        expect.objectContaining({
          nodeId: 'Tool:t1',
          toolId: 'tool-3',
          nodeName: 'Agent:a1 / Perplexity',
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.apiKeyMissing',
        }),
      );
    },
  );

  it.each([
    ['tool_name', { tool_name: 'PerplexitySearch' }],
    ['name', { name: ' perplexity ' }],
    [
      'blank component_name then tool_name',
      { component_name: '', tool_name: 'perplexity_search' },
    ],
    [
      'blank component_name and tool_name then name',
      { component_name: ' ', tool_name: '', name: 'perplexitysearch' },
    ],
  ])(
    'flags an agent-embedded Perplexity tool named through %s without an API key',
    (_label, discriminator) => {
      const agent = makeNode('Agent:a1', 'Agent', {
        llm_id: 'model-1',
        tools: [{ ...discriminator, id: 'tool-4', params: { api_key: '' } }],
      });

      const issues = collect({
        nodes: [agent, makeNode('Tool:t1', 'Tool')],
        edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
      });

      expect(issues).toContainEqual(
        expect.objectContaining({
          nodeId: 'Tool:t1',
          toolId: 'tool-4',
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.apiKeyMissing',
        }),
      );
    },
  );

  it('does not flag a tool whose component_name is another tool even if name says Perplexity', () => {
    const agent = makeNode('Agent:a1', 'Agent', {
      llm_id: 'model-1',
      tools: [
        {
          component_name: 'TavilySearch',
          name: 'perplexity',
          id: 'tool-5',
          params: { api_key: '' },
        },
      ],
    });

    const issues = collect({
      nodes: [agent, makeNode('Tool:t1', 'Tool')],
      edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
    });

    expect(issues).not.toContainEqual(
      expect.objectContaining({ messageKey: 'flow.apiKeyMissing' }),
    );
  });

  it('passes an agent-embedded tool with an API key and skips other tools', () => {
    const agent = makeNode('Agent:a1', 'Agent', {
      llm_id: 'model-1',
      tools: [
        {
          component_name: 'SofyaSearch',
          id: 'tool-1',
          name: 'Sofya',
          params: { api_key: 'secret' },
        },
        {
          component_name: 'ExeSQL',
          id: 'tool-2',
          params: {
            db_type: 'mysql',
            database: 'db',
            username: 'root',
            host: 'db.internal',
            port: 3306,
            password: 'secret',
            max_records: 1024,
          },
        },
      ],
    });

    const issues = collect({ nodes: [agent] });

    expect(
      issues.filter((x) => x.messageKey === 'flow.apiKeyMissing'),
    ).toHaveLength(0);
  });

  it('flags an agent-embedded ExeSQL tool with incomplete connection fields', () => {
    const agent = makeNode('Agent:a1', 'Agent', {
      llm_id: 'model-1',
      tools: [
        {
          component_name: 'ExeSQL',
          id: 'tool-1',
          name: 'QueryOrders',
          params: { db_type: 'mysql', username: 'root', port: 3306 },
        },
      ],
    });

    const issues = collect({
      nodes: [agent, makeNode('Tool:t1', 'Tool')],
      edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Tool:t1',
        toolId: 'tool-1',
        nodeName: 'Agent:a1 / QueryOrders',
        operatorLabel: 'ExeSQL',
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.nodeFormInvalid',
        blocksRun: true,
      }),
    );
  });

  it('passes an agent-embedded ExeSQL tool with complete connection fields', () => {
    const agent = makeNode('Agent:a1', 'Agent', {
      llm_id: 'model-1',
      tools: [
        {
          component_name: 'ExeSQL',
          id: 'tool-1',
          params: {
            db_type: 'trino',
            database: 'db',
            username: 'root',
            host: 'db.internal',
            port: 8080,
            max_records: 1024,
          },
        },
      ],
    });

    const issues = collect({ nodes: [agent] });

    expect(
      issues.filter((x) => x.messageKey === 'flow.nodeFormInvalid'),
    ).toHaveLength(0);
  });
});

describe('collectCanvasIssues: agent-embedded retrieval tools', () => {
  const agentWithTool = () =>
    makeNode('Agent:a1', 'Agent', {
      llm_id: 'model-1',
      tools: [
        {
          component_name: 'Retrieval',
          id: 'tool-1',
          name: 'Docs',
          params: { retrieval_from: 'dataset', dataset_ids: [] },
        },
      ],
    });

  it('attributes the issue to the Tool canvas node when it exists', () => {
    const issues = collect({
      nodes: [agentWithTool(), makeNode('Tool:t1', 'Tool')],
      edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Tool:t1',
        toolId: 'tool-1',
        // Names the concrete tool under the concrete agent, not the Tool
        // node's own label ('flow.tool' on legacy canvases).
        nodeName: 'Agent:a1 / Docs',
        operatorLabel: 'Retrieval',
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.retrievalDatasetMissing',
      }),
    );
  });

  it('falls back to the agent node when there is no Tool canvas node', () => {
    const issues = collect({ nodes: [agentWithTool()] });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Agent:a1',
        nodeName: 'Agent:a1 / Docs',
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.retrievalDatasetMissing',
      }),
    );
  });

  it('distinguishes multiple retrieval tools of the same agent', () => {
    const agent = makeNode('Agent:a1', 'Agent', {
      llm_id: 'model-1',
      tools: [
        {
          component_name: 'Retrieval',
          id: 'tool-1',
          name: 'DocsA',
          params: { retrieval_from: 'dataset', dataset_ids: [] },
        },
        {
          component_name: 'Retrieval',
          id: 'tool-2',
          name: 'DocsB',
          params: { retrieval_from: 'memory', memory_ids: [] },
        },
      ],
    });

    const issues = collect({
      nodes: [agent, makeNode('Tool:t1', 'Tool')],
      edges: [makeEdge('Agent:a1', 'Tool:t1', 'tool')],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        toolId: 'tool-1',
        nodeName: 'Agent:a1 / DocsA',
        messageKey: 'flow.retrievalDatasetMissing',
      }),
    );
    expect(issues).toContainEqual(
      expect.objectContaining({
        toolId: 'tool-2',
        nodeName: 'Agent:a1 / DocsB',
        messageKey: 'flow.retrievalMemoryMissing',
      }),
    );
  });

  it('checks stale datasets and memories inside tool params', () => {
    const agent = makeNode('Agent:a1', 'Agent', {
      llm_id: 'model-1',
      tools: [
        {
          component_name: 'Retrieval',
          id: 'tool-1',
          params: { retrieval_from: 'memory', memory_ids: ['mem-gone'] },
        },
      ],
    });

    const issues = collect({
      nodes: [agent],
      memoryIds: new Set(['mem-1']),
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Agent:a1',
        type: CanvasIssueType.InvalidVariable,
        messageKey: 'flow.memoryUnavailable',
      }),
    );
  });
});

describe('collectCanvasIssues: compiler template group', () => {
  it('flags a Compiler node with an empty template group', () => {
    const issues = collect({
      nodes: [
        makeNode('Compiler:c1', 'Compiler', {
          compilation_template_group_id: '',
        }),
      ],
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Compiler:c1',
        type: CanvasIssueType.MissingRequired,
        messageKey: 'knowledgeConfiguration.compilationTemplateRequired',
        blocksRun: true,
      }),
    );
  });

  it('flags a template group the current user cannot resolve', () => {
    const issues = collect({
      nodes: [
        makeNode('Compiler:c1', 'Compiler', {
          compilation_template_group_id: 'g-gone',
        }),
      ],
      compilationTemplateGroupIds: new Set(['g-1']),
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        nodeId: 'Compiler:c1',
        type: CanvasIssueType.InvalidVariable,
        messageKey: 'knowledgeConfiguration.compilationTemplateUnavailable',
      }),
    );
  });

  it('skips the availability check while the group list is unsettled', () => {
    const issues = collect({
      nodes: [
        makeNode('Compiler:c1', 'Compiler', {
          compilation_template_group_id: 'g-gone',
        }),
      ],
    });

    expect(
      issues.filter(
        (x) =>
          x.messageKey ===
          'knowledgeConfiguration.compilationTemplateUnavailable',
      ),
    ).toHaveLength(0);
  });

  it('accepts a resolvable template group', () => {
    const issues = collect({
      nodes: [
        makeNode('Compiler:c1', 'Compiler', {
          compilation_template_group_id: 'g-1',
        }),
      ],
      compilationTemplateGroupIds: new Set(['g-1']),
    });

    expect(
      issues.filter(
        (x) =>
          x.messageKey ===
            'knowledgeConfiguration.compilationTemplateUnavailable' ||
          x.messageKey === 'knowledgeConfiguration.compilationTemplateRequired',
      ),
    ).toHaveLength(0);
  });

  it('ignores the same form key on non-Compiler nodes', () => {
    const issues = collect({
      nodes: [
        makeNode('Categorize:c1', 'Categorize', {
          compilation_template_group_id: '',
        }),
      ],
    });

    expect(
      issues.filter(
        (x) =>
          x.messageKey === 'knowledgeConfiguration.compilationTemplateRequired',
      ),
    ).toHaveLength(0);
  });
});

describe('collectCanvasIssues: extractor extraction toggles', () => {
  const extractIssues = (form: Record<string, any>) =>
    collect({
      nodes: [
        makeNode('Extractor:e1', 'Extractor', { llm_id: 'model-1', ...form }),
      ],
    }).filter((x) => x.nodeId === 'Extractor:e1');

  it('flags an enabled keywords group whose top_n is not positive', () => {
    const issues = extractIssues({ keywords: { enabled: true, top_n: 0 } });

    expect(issues).toContainEqual(
      expect.objectContaining({
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.extractorKeywordsTopNMissing',
      }),
    );
  });

  it('flags enabled questions and tags groups whose top_n is not positive', () => {
    const issues = extractIssues({
      questions: { enabled: true },
      tags: { enabled: true, top_n: -1, tag_file_id: 'tag-1' },
    });

    expect(issues).toContainEqual(
      expect.objectContaining({
        messageKey: 'flow.extractorQuestionsTopNMissing',
      }),
    );
    expect(issues).toContainEqual(
      expect.objectContaining({ messageKey: 'flow.extractorTagsTopNMissing' }),
    );
    // A tag file is selected, so no tag-file issue.
    expect(
      issues.some((x) => x.messageKey === 'flow.extractorTagFileMissing'),
    ).toBe(false);
  });

  it('flags an enabled tags group without a tag file', () => {
    const issues = extractIssues({ tags: { enabled: true, top_n: 3 } });

    expect(issues).toContainEqual(
      expect.objectContaining({ messageKey: 'flow.extractorTagFileMissing' }),
    );
    expect(
      issues.some((x) => x.messageKey === 'flow.extractorTagsTopNMissing'),
    ).toBe(false);
  });

  it('accepts switched-off groups and enabled groups with a positive top_n', () => {
    const issues = extractIssues({
      keywords: { enabled: false, top_n: 0 },
      questions: { enabled: true, top_n: 2 },
      tags: { enabled: true, top_n: 3, tag_file_id: 'tag-1' },
    });

    expect(
      issues.filter((x) => x.messageKey.startsWith('flow.extractor')),
    ).toHaveLength(0);
  });

  it('ignores legacy groups without the enabled key', () => {
    const issues = extractIssues({ keywords: { top_n: 0 } });

    expect(
      issues.filter((x) => x.messageKey.startsWith('flow.extractor')),
    ).toHaveLength(0);
  });
});
