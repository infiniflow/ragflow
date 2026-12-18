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

// Tests for the single-mode dsl-bridge.
//
// The bridge has exactly one wire shape. Public API under test:
// `initialEmptyDsl`, `importDsl`, `dslToGraph`, `graphToDsl`,
// `exportDsl`, `inferIsAgentFromImport`. The bridge has one wire
// shape and a single import path.

// ─── Round-trip stability integration tests ────────────────────────────
//
// These exercise the full bridge: `importDsl` → `dslToGraph` →
// `graphToDsl` → `dslToGraph` → `exportDsl`, and assert that the
// re-emitted payload matches the input modulo React-Flow-internal
// fields (`dragging`, `selected`, `measured`, `data.isHovered`).
// Those fields are transient UI state that React Flow re-derives on
// every mount, so a round-trip that flips them is harmless. Any
// other mismatch (semantic field, position, edge topology, …) is
// a real bug and fails the test.
//
// To add a new fixture, drop a JSON file under
// `internal/agent/dsl/testdata/` and add a `describe`
// block keyed by the fixture name. The diff helper classifies
// React-Flow internals automatically — no per-fixture work needed.

jest.mock('../../utils', () => ({
  buildDslComponentsByGraph: jest.fn(
    (_nodes, _edges, oldDslComponents) => oldDslComponents ?? {},
  ),
  buildDslGlobalVariables: jest.fn((dsl, globalVariables) => ({
    globals: dsl.globals,
    variables: globalVariables ?? dsl.variables ?? {},
  })),
}));

import { CanvasBackgroundMode } from '@/interfaces/database/agent';
import * as agentUtils from '../../utils';
import { buildDslGlobalVariables as realBuildDslGlobalVariables } from '../../utils/build-dsl-components';
import * as bridge from '../dsl-bridge';
const REACT_FLOW_NODE_INTERNALS = new Set(['dragging', 'selected', 'measured']);
const REACT_FLOW_EDGE_INTERNALS = new Set(['isHovered']);

const isInternalField = (path: string, key: string): boolean => {
  if (REACT_FLOW_NODE_INTERNALS.has(key)) return true;
  // Nested measured.* properties (measured.width, measured.height)
  // are React-Flow-managed and should be treated as internals.
  if (path.split('.').some((seg) => REACT_FLOW_NODE_INTERNALS.has(seg)))
    return true;
  if (REACT_FLOW_EDGE_INTERNALS.has(key)) {
    // Top-level `isHovered` on an edge, or nested under `edges[].data`.
    return /(^|\.)edges(\.|$|\[)/.test(path) || path.endsWith('.data');
  }
  return false;
};

interface Diff {
  warnings: string[];
  failures: string[];
}

const diffDsl = (expected: any, actual: any, path = ''): Diff => {
  const out: Diff = { warnings: [], failures: [] };
  compareInto(expected, actual, path, out);
  return out;
};

const compareInto = (
  expected: any,
  actual: any,
  path: string,
  out: Diff,
): void => {
  if (expected === actual) return;
  if (
    expected === null ||
    actual === null ||
    typeof expected !== typeof actual
  ) {
    record(out, path, 'value', expected, actual, '');
    return;
  }
  if (typeof expected !== 'object') {
    record(out, path, 'value', expected, actual, '');
    return;
  }
  const expArr = Array.isArray(expected);
  const actArr = Array.isArray(actual);
  if (expArr !== actArr) {
    out.failures.push(`${path}: array/object mismatch`);
    return;
  }
  if (expArr) {
    if (expected.length !== actual.length) {
      out.failures.push(
        `${path}: length ${expected.length} != ${actual.length}`,
      );
    }
    const n = Math.min(expected.length, actual.length);
    for (let i = 0; i < n; i++) {
      compareInto(expected[i], actual[i], `${path}[${i}]`, out);
    }
    return;
  }
  const allKeys = new Set([...Object.keys(expected), ...Object.keys(actual)]);
  for (const key of allKeys) {
    const sub = path ? `${path}.${key}` : key;
    if (!(key in expected)) {
      record(out, sub, 'missing in expected', undefined, actual[key], key);
      continue;
    }
    if (!(key in actual)) {
      record(out, sub, 'missing in actual', expected[key], undefined, key);
      continue;
    }
    if (typeof expected[key] === 'object' && expected[key] !== null) {
      compareInto(expected[key], actual[key], sub, out);
    } else if (expected[key] !== actual[key]) {
      record(out, sub, 'value', expected[key], actual[key], key);
    }
  }
};

const record = (
  out: Diff,
  path: string,
  kind: string,
  exp: any,
  act: any,
  key: string,
): void => {
  const msg = `${path}: ${kind} (${stableStr(exp)} vs ${stableStr(act)})`;
  if (isInternalField(path, key)) {
    out.warnings.push(msg);
  } else {
    out.failures.push(msg);
  }
};

const stableStr = (v: any): string => {
  if (v === undefined) return 'undefined';
  if (typeof v === 'string') return JSON.stringify(v);
  try {
    return JSON.stringify(v);
  } catch {
    return String(v);
  }
};

// roundTrip imports `input`, re-derives the React-Flow state, and
// re-exports — returning the export payload. The bridge has one
// wire shape; `importDsl` reads the canonical `graph` block and
// normalises the rest of the dsl shape.
const roundTrip = (bridge: any, input: any): any => {
  const imported = bridge.importDsl(input, true);
  const { nodes, edges } = bridge.dslToGraph(imported);
  // Re-derive dsl from React-Flow state (mirrors what the canvas
  // store does on every edit), then re-import to flatten transient
  // fields the way GetAgent would, then export.
  const redrawn = bridge.graphToDsl(nodes, edges, imported);
  const { nodes: n2, edges: e2 } = bridge.dslToGraph(redrawn);
  return bridge.exportDsl(n2, e2, redrawn);
};

describe('dsl-bridge round-trip stability', () => {
  // Realistic v2 fixture with React-Flow-internal fields, inlined
  // here so the test is self-contained.
  const v2CrawlerLike = {
    graph: {
      nodes: [
        {
          id: 'begin',
          type: 'beginNode',
          position: { x: 218.5, y: 138.5 },
          data: { label: 'Begin', name: 'begin', form: { prologue: 'Hi' } },
          sourcePosition: 'left',
          targetPosition: 'right',
          dragging: false,
          selected: false,
          measured: { width: 200, height: 81 },
        },
        {
          id: 'Crawler:BusyHatsSink',
          type: 'ragNode',
          position: { x: 385.29, y: 264.35 },
          data: {
            label: 'Crawler',
            name: 'Crawler_0',
            form: { extract_type: 'markdown', query: 'https://example.com' },
          },
          sourcePosition: 'right',
          targetPosition: 'left',
          dragging: false,
          selected: true,
          measured: { width: 200, height: 49 },
        },
        {
          id: 'Message:QuietMonkeysLead',
          type: 'messageNode',
          position: { x: 554.79, y: 120.35 },
          data: {
            label: 'Message',
            name: 'Reply_0',
            form: { content: ['{Crawler:BusyHatsSink@content}'] },
          },
          sourcePosition: 'right',
          targetPosition: 'left',
          dragging: false,
          selected: false,
          measured: { width: 200, height: 85 },
        },
      ],
      edges: [
        {
          id: 'xy-edge__beginstart-Crawler:BusyHatsSinkend',
          source: 'begin',
          sourceHandle: 'start',
          target: 'Crawler:BusyHatsSink',
          targetHandle: 'end',
          data: { isHovered: false },
        },
        {
          id: 'xy-edge__Crawler:BusyHatsSinkstart-Message:QuietMonkeysLeadend',
          source: 'Crawler:BusyHatsSink',
          sourceHandle: 'start',
          target: 'Message:QuietMonkeysLead',
          targetHandle: 'end',
          data: { isHovered: false },
        },
      ],
    },
    components: {
      begin: {
        obj: {
          component_name: 'Begin',
          params: { prologue: 'Hi', mode: 'conversational' },
        },
        downstream: ['Crawler:BusyHatsSink'],
        upstream: [],
      },
      'Crawler:BusyHatsSink': {
        obj: {
          component_name: 'Crawler',
          params: { extract_type: 'markdown', query: 'https://example.com' },
        },
        downstream: ['Message:QuietMonkeysLead'],
        upstream: ['begin'],
      },
      'Message:QuietMonkeysLead': {
        obj: {
          component_name: 'Message',
          params: { content: ['{Crawler:BusyHatsSink@content}'] },
        },
        downstream: [],
        upstream: ['Crawler:BusyHatsSink'],
      },
    },
    retrieval: [],
    history: [],
    path: [],
    variables: [],
    globals: {
      'sys.conversation_turns': 0,
      'sys.date': '',
      'sys.files': [],
      'sys.history': [],
      'sys.query': '',
      'sys.user_id': '',
    },
  };

  // importDsl strict-graph contract: only payloads with
  // `raw.graph.nodes` render as-is. Everything else — a
  // components-only payload, a `_layout`-only payload (legacy
  // v1 export, intentionally ignored), or an empty file —
  // falls through to the empty seed. This is the documented
  // contract as of 2026-06: the bridge has one wire shape and
  // import accepts only the canonical graph block.
  describe('importDsl strict-graph contract', () => {
    it('components-only payload → empty seed (no fallback derivation)', () => {
      const componentsOnly = {
        components: {
          begin: {
            obj: { component_name: 'Begin', params: {} },
            downstream: [],
            upstream: [],
          },
        },
      };
      const out = bridge.importDsl(componentsOnly, true) as any;
      expect(out.graph.nodes).toEqual([]);
      expect(out.graph.edges).toEqual([]);
      // components-only payload (no `graph.nodes`) falls through
      // to the empty seed; components from the input are NOT
      // propagated because the strict-graph contract only
      // renders what comes in via `graph`.
      expect(out.components).toEqual(bridge.initialEmptyDsl(true).components);
    });

    it('_layout-only payload (legacy v1 export) → empty seed', () => {
      // The front-end previously read `dsl._layout` to recover
      // canvas positions from historical v1 export files. As of
      // the v1/v2 split removal, `_layout` is no longer part of
      // the wire contract and is silently dropped — a payload
      // that carries only `_layout` (and nothing else) renders
      // as an empty canvas.
      const layoutOnly = {
        _layout: {
          nodes: [
            {
              id: 'begin',
              type: 'beginNode',
              position: { x: 50, y: 200 },
              data: { label: 'Begin', name: 'begin' },
            },
          ],
          edges: [],
        },
      };
      const out = bridge.importDsl(layoutOnly, true) as any;
      expect(out.graph.nodes).toEqual([]);
      expect(out.graph.edges).toEqual([]);
    });

    it('empty file → empty seed', () => {
      const out = bridge.importDsl({}, true) as any;
      expect(out.graph.nodes).toEqual([]);
      expect(out.graph.edges).toEqual([]);
    });
  });

  it('v2 input round-trip: graph + components survive export (modulo RF internals)', () => {
    const exported = roundTrip(bridge, v2CrawlerLike) as any;

    // The structural parts (graph, components) must be byte-stable.
    // Top-level envelope fields like `retrieval`/`history` are
    // stripped by v2 exportDsl on purpose, so we focus on `graph`
    // and `components` — the two payloads that carry the canvas
    // state.
    const diff = diffDsl(v2CrawlerLike.graph, exported.graph, 'graph');
    if (diff.warnings.length > 0) {
      // oxlint-disable-next-line no-console
      console.warn(
        '[v2 round-trip] React-Flow-internal mismatches (warnings, not failures):',
        diff.warnings,
      );
    }
    expect(diff.failures).toEqual([]);

    // Components round-trip too
    expect(exported.components).toBeDefined();
    expect(Object.keys(exported.components)).toHaveLength(3);
    expect(exported.components['Crawler:BusyHatsSink'].obj.component_name).toBe(
      'Crawler',
    );
  });

  it('diffDsl: semantic field mismatch → failure, RF internal → warning', () => {
    // Direct unit test of the diff classifier, independent of the
    // bridge. Verifies that the warning/failure split behaves the
    // way downstream tests rely on.
    const expected = {
      id: 'n1',
      type: 'beginNode',
      position: { x: 100, y: 100 },
      dragging: false,
      selected: false,
      measured: { width: 200, height: 81 },
    };
    const actual = {
      id: 'n1',
      type: 'beginNode',
      position: { x: 999, y: 100 }, // semantic mismatch
      dragging: true, // RF internal
      selected: true, // RF internal
      measured: { width: 999, height: 81 }, // RF internal
    };
    const diff = diffDsl(expected, actual);
    expect(diff.warnings).toEqual(
      expect.arrayContaining([
        expect.stringMatching(/dragging/),
        expect.stringMatching(/selected/),
        expect.stringMatching(/measured/),
      ]),
    );
    expect(diff.failures).toEqual(['position.x: value (100 vs 999)']);
  });

  it('normalizes legacy iteration group nodes to the custom iteration node type', () => {
    const legacyIterationDsl = {
      graph: {
        nodes: [
          {
            id: 'StringTransform:SplitCSV',
            type: 'ragNode',
            position: { x: 0, y: 0 },
            data: { label: 'StringTransform', name: 'SplitCSV', form: {} },
          },
          {
            id: 'Iteration:IterateList',
            type: 'group',
            position: { x: 100, y: 0 },
            data: { label: 'Iteration', name: 'IterateList', form: {} },
          },
          {
            id: 'Message:IterDone',
            type: 'messageNode',
            position: { x: 200, y: 0 },
            data: { label: 'Message', name: 'IterDone', form: { content: [] } },
          },
        ],
        edges: [
          {
            id: 'xy-edge__StringTransform:SplitCSVstart-Iteration:IterateListend',
            source: 'StringTransform:SplitCSV',
            sourceHandle: 'start',
            target: 'Iteration:IterateList',
            targetHandle: 'end',
          },
          {
            id: 'xy-edge__Iteration:IterateListstart-Message:IterDoneend',
            source: 'Iteration:IterateList',
            sourceHandle: 'start',
            target: 'Message:IterDone',
            targetHandle: 'end',
          },
        ],
      },
      components: {
        'StringTransform:SplitCSV': {
          obj: { component_name: 'StringTransform', params: {} },
          downstream: ['Iteration:IterateList'],
          upstream: [],
        },
        'Iteration:IterateList': {
          obj: { component_name: 'Iteration', params: {} },
          downstream: ['Message:IterDone'],
          upstream: ['StringTransform:SplitCSV'],
        },
        'Message:IterDone': {
          obj: { component_name: 'Message', params: { content: [] } },
          downstream: [],
          upstream: ['Iteration:IterateList'],
        },
      },
    };

    const imported = bridge.importDsl(legacyIterationDsl as any, true) as any;
    expect(
      imported.graph.nodes.find(
        (node: any) => node.id === 'Iteration:IterateList',
      )?.type,
    ).toBe('iterationNode');

    const { nodes } = bridge.dslToGraph(imported);
    expect(
      nodes.find((node: any) => node.id === 'Iteration:IterateList')?.type,
    ).toBe('iterationNode');
  });
});

describe('graphToDsl canvasBackground', () => {
  const globals = {
    'sys.query': 'keep',
    'sys.widget_settings': { theme: 'dark' },
  };
  const variables = { city: { type: 'line', value: 'Ankara' } };
  const oldDsl = {
    globals,
    variables,
    canvasBackground: { mode: 'color', color: '#111111' },
    components: {},
    history: [],
    retrieval: [],
  };

  it('lets the live background replace a stale dsl value without touching globals or variables', () => {
    const live = { mode: CanvasBackgroundMode.Color, color: '#f4f4f5' };
    const saved = bridge.graphToDsl([], [], oldDsl as any, undefined, live);

    expect(saved.canvasBackground).toEqual(live);
    expect(saved.globals).toBe(globals);
    expect(saved.variables).toEqual(variables);
    expect(saved.globals).not.toHaveProperty('canvasBackground');
  });

  it('keeps the live background on a variable-save build', () => {
    jest
      .mocked(agentUtils.buildDslGlobalVariables)
      .mockImplementationOnce(realBuildDslGlobalVariables);
    const live = {
      mode: CanvasBackgroundMode.Image,
      image: 'data:image/jpeg;base64,aaaa',
    };
    const nextVariables = { topic: { type: 'line', value: 'tax' } };
    const saved = bridge.graphToDsl(
      [],
      [],
      oldDsl as any,
      nextVariables as any,
      live,
    );

    expect(saved.canvasBackground).toEqual(live);
    expect(saved.variables).toEqual(nextVariables);
    expect(saved.globals).toEqual({
      ...globals,
      'env.topic': 'tax',
    });
    expect(saved.globals).not.toHaveProperty('canvasBackground');
  });
});
