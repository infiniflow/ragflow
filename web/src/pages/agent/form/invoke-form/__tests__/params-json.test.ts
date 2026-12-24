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
  formatInvokeParamsJson,
  InvokeParamsIssueType,
  InvokeVariableRow,
  parseInvokeParamsJson,
  readInvokeVariableRows,
  RefDescriptorKey,
} from '../params-json';

describe('formatInvokeParamsJson', () => {
  it('keeps JSON scalar types and nests object rows', () => {
    const rows: InvokeVariableRow[] = [
      { key: 'text', type: 'string', value: 'hello' },
      { key: 'size', type: 'string', value: 10 },
      { key: 'enabled', type: 'string', value: true },
      { key: 'filter', type: 'object', value: { status: 'open' } },
    ];

    expect(JSON.parse(formatInvokeParamsJson(rows))).toEqual({
      text: 'hello',
      size: 10,
      enabled: true,
      filter: { status: 'open' },
    });
  });

  it('renders a reference row as a $ref descriptor', () => {
    const rows: InvokeVariableRow[] = [
      { key: 'date', ref: 'sys.date' },
      { key: 'filter', ref: 'search_0@result', type: 'object' },
    ];

    expect(JSON.parse(formatInvokeParamsJson(rows))).toEqual({
      date: { [RefDescriptorKey]: 'sys.date' },
      filter: { [RefDescriptorKey]: 'search_0@result', type: 'object' },
    });
  });

  it('parses a legacy object row stored as a JSON string', () => {
    const rows: InvokeVariableRow[] = [
      { key: 'filter', type: 'object', value: '{"status":"open"}' },
    ];

    expect(JSON.parse(formatInvokeParamsJson(rows))).toEqual({
      filter: { status: 'open' },
    });
  });

  it('skips rows without a key and renders a missing value as null', () => {
    const rows: InvokeVariableRow[] = [
      { key: '  ', type: 'string', value: 'stale' },
      { key: 'empty' },
    ];

    expect(JSON.parse(formatInvokeParamsJson(rows))).toEqual({ empty: null });
  });

  it('formats an empty row list as an empty object', () => {
    expect(formatInvokeParamsJson([])).toBe('{}');
  });
});

describe('parseInvokeParamsJson', () => {
  it('parses scalars, arrays, objects, and references', () => {
    const result = parseInvokeParamsJson(
      JSON.stringify({
        text: 'hello',
        size: 10,
        enabled: false,
        tags: ['a', 'b'],
        filter: { status: 'open' },
        date: { [RefDescriptorKey]: 'sys.date' },
        objectRef: { [RefDescriptorKey]: 'search_0@result', type: 'object' },
      }),
    );

    expect(result.issues).toEqual([]);
    expect(result.rows).toEqual([
      { key: 'text', type: 'string', value: 'hello' },
      { key: 'size', type: 'string', value: 10 },
      { key: 'enabled', type: 'string', value: false },
      { key: 'tags', type: 'string', value: ['a', 'b'] },
      { key: 'filter', type: 'object', value: { status: 'open' } },
      { key: 'date', ref: 'sys.date' },
      { key: 'objectRef', ref: 'search_0@result', type: 'object' },
    ]);
  });

  it('rejects text that is not a JSON object', () => {
    expect(
      parseInvokeParamsJson('{"a": 1').issues.map((issue) => issue.type),
    ).toEqual([InvokeParamsIssueType.InvalidJson]);
    expect(
      parseInvokeParamsJson('[{"key":"a","value":1}]').issues.map(
        (issue) => issue.type,
      ),
    ).toEqual([InvokeParamsIssueType.NotObject]);
    expect(
      parseInvokeParamsJson('null').issues.map((issue) => issue.type),
    ).toEqual([InvokeParamsIssueType.NotObject]);
  });

  it('reports row-level problems and drops those rows', () => {
    const result = parseInvokeParamsJson(
      JSON.stringify({
        '': 'blank key',
        nullValue: null,
        emptyValue: '',
        brokenRef: { [RefDescriptorKey]: '' },
        badRefType: { [RefDescriptorKey]: 'sys.date', type: 'number' },
      }),
    );

    expect(result.rows).toEqual([]);
    expect(result.issues).toEqual([
      { key: '', type: InvokeParamsIssueType.BlankKey },
      { key: 'nullValue', type: InvokeParamsIssueType.NullValue },
      { key: 'emptyValue', type: InvokeParamsIssueType.EmptyValue },
      { key: 'brokenRef', type: InvokeParamsIssueType.InvalidRef },
      { key: 'badRefType', type: InvokeParamsIssueType.InvalidRefType },
    ]);
  });

  it('treats an object with extra keys as a literal object, not a reference', () => {
    const value = { [RefDescriptorKey]: 'sys.date', other: true };
    const result = parseInvokeParamsJson(JSON.stringify({ literal: value }));

    expect(result.issues).toEqual([]);
    expect(result.rows).toEqual([{ key: 'literal', type: 'object', value }]);
  });
});

describe('row round trip', () => {
  it('restores the persisted rows from the formatted text', () => {
    const rows: InvokeVariableRow[] = [
      { key: 'text', type: 'string', value: 'hello' },
      { key: 'size', type: 'string', value: 10 },
      { key: 'filter', type: 'object', value: { status: 'open' } },
      { key: 'date', ref: 'sys.date' },
      { key: 'objectRef', ref: 'search_0@result', type: 'object' },
    ];

    expect(parseInvokeParamsJson(formatInvokeParamsJson(rows))).toEqual({
      rows,
      issues: [],
    });
  });

  it('canonicalizes a legacy object row stored as a JSON string', () => {
    const rows: InvokeVariableRow[] = [
      { key: 'legacy', type: 'object', value: '{"nested":true}' },
    ];

    expect(parseInvokeParamsJson(formatInvokeParamsJson(rows))).toEqual({
      rows: [{ key: 'legacy', type: 'object', value: { nested: true } }],
      issues: [],
    });
  });
});

describe('readInvokeVariableRows', () => {
  it('keeps the persisted fields and drops malformed entries', () => {
    expect(
      readInvokeVariableRows([
        'not-a-row',
        { key: 'a', ref: 'sys.query', type: 'string', value: 'ignored' },
        { key: 'b', type: 'object', value: { nested: true } },
        { value: 1 },
      ]),
    ).toEqual([
      { key: 'a', ref: 'sys.query', type: 'string', value: 'ignored' },
      { key: 'b', type: 'object', value: { nested: true } },
      { key: '', value: 1 },
    ]);
  });

  it('returns no rows for a non-array value', () => {
    expect(readInvokeVariableRows(undefined)).toEqual([]);
    expect(readInvokeVariableRows('not-an-array')).toEqual([]);
  });
});
