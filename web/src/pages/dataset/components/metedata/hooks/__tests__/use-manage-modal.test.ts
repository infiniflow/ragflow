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

import { util } from '../use-manage-modal';

jest.mock('@/components/ui/message', () => ({}));
jest.mock('@/hooks/common-hooks', () => ({}));
jest.mock('@/hooks/logic-hooks/use-row-selection', () => ({}));
jest.mock('@/hooks/use-document-request', () => ({}));
jest.mock('@/services/knowledge-service', () => ({}));

describe('metadata time precision settings', () => {
  it('keeps the precision after saving and reopening', () => {
    const settings = [
      { key: 'published', type: 'time', time_precision: 'month' as const },
    ];
    const [row] = util.metaDataSettingJSONToMetaDataTableData(settings);

    expect(row.timePrecision).toBe('month');
    expect(util.tableDataToMetaDataSettingJSON([row])).toEqual([
      expect.objectContaining(settings[0]),
    ]);
  });

  it('drops the precision when the field is no longer a time', () => {
    const [saved] = util.tableDataToMetaDataSettingJSON([
      {
        field: 'published',
        description: '',
        values: [],
        valueType: 'string',
        timePrecision: 'month',
      },
    ]) as Array<Record<string, any>>;

    expect(saved).not.toHaveProperty('time_precision');
  });
});

describe('metadata restriction settings', () => {
  it.each(['string', 'list'] as const)(
    'keeps a disabled %s restriction off after saving and reopening',
    (type) => {
      const [row] = util.metaDataSettingJSONToMetaDataTableData([
        { key: 'category', type, enum: ['legal', 'finance'] },
      ]);
      row.restrictDefinedValues = false;

      const saved = util.tableDataToMetaDataSettingJSON([row]);
      const [reopened] = util.metaDataSettingJSONToMetaDataTableData(saved);

      expect(saved).toEqual([
        expect.objectContaining({ key: 'category', type, enum: [] }),
      ]);
      expect(reopened.restrictDefinedValues).toBe(false);
      expect(row.values).toEqual(['legal', 'finance']);
    },
  );

  it('removes a restriction imported from a JSON schema item enum', () => {
    const [row] = util.metaDataSettingJSONToMetaDataTableData({
      properties: {
        categories: { type: 'list', items: { enum: ['legal', 'finance'] } },
      },
    });
    expect(row.restrictDefinedValues).toBe(true);

    const saved = util.tableDataToMetaDataSettingJSON([
      { ...row, restrictDefinedValues: false },
    ]);

    expect(util.metaDataSettingJSONToMetaDataTableData(saved)[0]).toMatchObject(
      {
        values: [],
        restrictDefinedValues: false,
      },
    );
  });

  it.each([
    ['string', true],
    ['string', undefined],
    ['list', true],
    ['list', undefined],
  ] as const)(
    'preserves %s allowed values when the restriction flag is %s',
    (valueType, restrictDefinedValues) => {
      const row = {
        field: 'category',
        description: 'Document category',
        valueType,
        values: ['legal', 'finance'],
        restrictDefinedValues,
      };
      const saved = util.tableDataToMetaDataSettingJSON([row]);

      expect(util.metaDataSettingJSONToMetaDataTableData(saved)[0]).toEqual({
        ...row,
        restrictDefinedValues: true,
      });
    },
  );

  it.each(['string', 'list', 'number', 'time'] as const)(
    'keeps unrestricted %s fields without enum values',
    (valueType) => {
      const row = {
        field: 'field',
        description: '',
        valueType,
        values: [],
        restrictDefinedValues: false,
      };
      const saved = util.tableDataToMetaDataSettingJSON([row]);

      expect(util.metaDataSettingJSONToMetaDataTableData(saved)[0]).toEqual(
        row,
      );
    },
  );

  it('preserves document values independently of the schema restriction', () => {
    expect(
      util.tableDataToMetaDataJSON([
        {
          field: 'category',
          description: '',
          values: ['legal', 'finance'],
          restrictDefinedValues: false,
        },
      ]),
    ).toEqual({ category: ['legal', 'finance'] });
  });
});
