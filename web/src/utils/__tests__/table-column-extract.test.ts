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

import { extractTableColumns, isTableFile } from '../table-column-extract';

describe('table upload columns', () => {
  it('uses tabs for TSV files with commas in the column names', async () => {
    const file = new File(
      ['question, aliases\tanswer, notes\nwhere, exactly?\tParis, France'],
      'faq.TSV',
    );
    expect(isTableFile(file)).toBe(true);
    await expect(extractTableColumns(file)).resolves.toEqual([
      'question, aliases',
      'answer, notes',
    ]);
  });

  it('still detects the delimiter of a CSV export', async () => {
    const file = new File(['question;answer\nWhere?;Paris'], 'faq.csv');
    await expect(extractTableColumns(file)).resolves.toEqual([
      'question',
      'answer',
    ]);
  });
});
