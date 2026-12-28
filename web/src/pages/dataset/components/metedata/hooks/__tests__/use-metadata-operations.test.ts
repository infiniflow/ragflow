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

import { act, renderHook } from '@testing-library/react';
import type { IMetaDataTableData, MetadataValueType } from '../../interface';
import { useMetadataOperations, util } from '../use-manage-modal';

describe('confirming a values dialog in the metadata table', () => {
  const row = (
    field: string,
    values: string[],
    valueType: MetadataValueType = 'string',
  ): IMetaDataTableData => ({ field, description: '', values, valueType });

  it('replaces the values of an existing field instead of merging them', () => {
    // Adding a field whose name is already in the table edits that field: the
    // full-field write the server receives carries the new value list only, so
    // the table must not keep values the reader never chose.
    const before = [row('character', ['关羽', '张辽']), row('year', ['2026'])];
    const after = util.upsertMetadataTableData(
      before,
      before.length,
      row('character', ['孙权']),
    );

    expect(after).toEqual([row('character', ['孙权']), row('year', ['2026'])]);
  });

  it('appends a field the table does not have', () => {
    const before = [row('character', ['关羽'])];
    const after = util.upsertMetadataTableData(
      before,
      before.length,
      row('year', ['2026'], 'number'),
    );

    expect(after).toEqual([
      row('character', ['关羽']),
      row('year', ['2026'], 'number'),
    ]);
  });

  it('replaces the edited row in place', () => {
    const before = [row('character', ['关羽']), row('year', ['2026'])];
    const after = util.upsertMetadataTableData(
      before,
      1,
      row('year', ['2027'], 'number'),
    );

    expect(after).toEqual([
      row('character', ['关羽']),
      row('year', ['2027'], 'number'),
    ]);
  });

  it('keeps one row when an edit renames a field onto another one', () => {
    const before = [row('character', ['关羽']), row('year', ['2026'])];
    const after = util.upsertMetadataTableData(
      before,
      1,
      row('character', ['孙权']),
    );

    expect(after).toEqual([row('character', ['孙权'])]);
  });
});

describe('a full-field write replaces what was queued for that field', () => {
  it('drops an earlier per-value edit of the same field', () => {
    const { result } = renderHook(useMetadataOperations);
    act(() => {
      result.current.addUpdateValue('character', '关羽', '张辽', 'string');
    });
    act(() => {
      result.current.addUpdateValue('character', '', ['关羽', '孙权'], 'list');
    });

    expect(result.current.operations.updates).toEqual([
      {
        key: 'character',
        match: '',
        value: ['关羽', '孙权'],
        value_type: 'list',
      },
    ]);
  });

  it('keeps the queued edits of other fields', () => {
    const { result } = renderHook(useMetadataOperations);
    act(() => {
      result.current.addUpdateValue('author', 'Alice', 'Alicia', 'string');
    });
    act(() => {
      result.current.addUpdateValue('character', '', ['关羽'], 'list');
    });

    expect(result.current.operations.updates).toEqual([
      { key: 'author', match: 'Alice', value: 'Alicia', value_type: 'string' },
      { key: 'character', match: '', value: ['关羽'], value_type: 'list' },
    ]);
  });
});

describe.each<[MetadataValueType, string[], string | string[]]>([
  ['list', ['first', 'second'], ['first', 'second']],
  ['string', ['published'], 'published'],
  ['time', ['2026-11-24 10:30:00'], '2026-11-24 10:30:00'],
  ['number', ['42'], '42'],
])('delete and add a %s metadata field', (valueType, values, value) => {
  it.each(['status', 'replacement'])('preserves the new field %s', (newKey) => {
    const { result } = renderHook(useMetadataOperations);
    act(() => {
      result.current.addDeleteRow('status');
      result.current.addUpdateValue(newKey, '', values, valueType);
    });

    expect(result.current.operations).toEqual({
      updates: [
        {
          key: newKey,
          match: '',
          value,
          value_type: valueType,
        },
      ],
      deletes: newKey === 'status' ? [] : [{ key: 'status' }],
    });
  });

  it('keeps a field deletion made after the addition', () => {
    const { result } = renderHook(useMetadataOperations);
    act(() => {
      result.current.addUpdateValue('status', '', values, valueType);
      result.current.addDeleteRow('status');
    });
    expect(result.current.operations.deletes).toEqual([{ key: 'status' }]);
  });
});

describe('a rename onto an earlier row keeps the confirmed values', () => {
  it('replaces the colliding row with the confirmation, not the other way round', () => {
    // The reverse of the case above: the edited row sits before the row it now
    // shares a name with. Keeping the row that comes later in the array would
    // show the reader the values they replaced, while the queued write carried
    // the new ones.
    const before: IMetaDataTableData[] = [
      {
        field: 'character',
        description: '',
        values: ['关羽'],
        valueType: 'string',
      },
      { field: 'year', description: '', values: ['2026'], valueType: 'string' },
    ];
    const after = util.upsertMetadataTableData(before, 0, {
      field: 'year',
      description: '',
      values: ['2027'],
      valueType: 'number',
    });

    expect(after).toEqual([
      { field: 'year', description: '', values: ['2027'], valueType: 'number' },
    ]);
  });
});

describe('a deletion and the edits queued for the same field', () => {
  it('drops the edits when the whole field is deleted', () => {
    const { result } = renderHook(useMetadataOperations);
    act(() => {
      result.current.addUpdateValue('status', '', ['active'], 'list');
    });
    act(() => {
      result.current.addDeleteRow('status');
    });

    // Sending an update and a delete for one field would leave the outcome to the
    // order the server applies them in.
    expect(result.current.operations).toEqual({
      updates: [],
      deletes: [{ key: 'status' }],
    });
  });

  it('drops the edits of every key a batch delete names, and keeps the others', () => {
    const { result } = renderHook(useMetadataOperations);
    act(() => {
      result.current.addUpdateValue('a', '', ['1'], 'list');
      result.current.addUpdateValue('b', '', ['2'], 'list');
      result.current.addUpdateValue('c', '', ['3'], 'list');
    });
    act(() => {
      result.current.addDeleteBatch(['a', 'b']);
    });

    expect(result.current.operations.updates).toEqual([
      { key: 'c', match: '', value: ['3'], value_type: 'list' },
    ]);
    expect(result.current.operations.deletes).toEqual([
      { key: 'a' },
      { key: 'b' },
    ]);
  });

  it('drops only the edit that replaced the value being deleted', () => {
    const { result } = renderHook(useMetadataOperations);
    act(() => {
      result.current.addUpdateValue('author', 'Alice', 'Alicia', 'string');
      result.current.addUpdateValue('author', 'Bob', 'Bobby', 'string');
    });
    act(() => {
      result.current.addDeleteValue('author', 'Alice');
    });

    expect(result.current.operations.updates).toEqual([
      { key: 'author', match: 'Bob', value: 'Bobby', value_type: 'string' },
    ]);
    expect(result.current.operations.deletes).toEqual([
      { key: 'author', value: 'Alice' },
    ]);
  });

  it('does not queue the same value deletion twice', () => {
    const { result } = renderHook(useMetadataOperations);
    act(() => {
      result.current.addDeleteValue('author', 'Alice');
      result.current.addDeleteValue('author', 'Alice');
    });

    expect(result.current.operations.deletes).toEqual([
      { key: 'author', value: 'Alice' },
    ]);
  });
});
