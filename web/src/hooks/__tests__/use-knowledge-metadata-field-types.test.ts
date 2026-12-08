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

import { mergeMetadataFieldTypes } from '../use-knowledge-request';

describe('mergeMetadataFieldTypes', () => {
  it('takes a mixed key as the collection the backend reports', () => {
    // doc1 stores tags as ["abc","def"], doc2 as "hij": the backend folds that
    // into type "list".
    const fieldTypes = mergeMetadataFieldTypes([{ tags: { type: 'list' } }]);

    expect(fieldTypes).toEqual({ tags: 'list' });
  });

  it('takes the type each summary reports', () => {
    expect(
      mergeMetadataFieldTypes([
        { tags: { type: 'list' }, author: { type: 'string' } },
      ]),
    ).toEqual({ tags: 'list', author: 'string' });
  });

  it('lets a collection in one dataset win over scalars in another', () => {
    const fieldTypes = mergeMetadataFieldTypes([
      { tags: { type: 'string' } },
      { tags: { type: 'list' } },
    ]);

    expect(fieldTypes).toEqual({ tags: 'list' });
  });

  it('keeps the first scalar type when no dataset reports a collection', () => {
    expect(
      mergeMetadataFieldTypes([
        { year: { type: 'number' } },
        { year: { type: 'string' } },
      ]),
    ).toEqual({ year: 'number' });
  });

  it('ignores empty, missing and untyped summaries', () => {
    expect(
      mergeMetadataFieldTypes([
        undefined,
        {},
        { blank: {} },
        { time: { type: 'time' } },
      ]),
    ).toEqual({ time: 'time' });
  });
});
