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

import { IDataset } from '@/interfaces/database/dataset';

import { canGenerateWiki } from './wiki-generation-eligibility';

function dataset(overrides: Partial<IDataset> = {}): IDataset {
  return {
    chunk_count: 1,
    pipeline_id: '',
    parser_config: {},
    ...overrides,
  } as IDataset;
}

describe('canGenerateWiki', () => {
  it('requires parsed chunks', () => {
    expect(
      canGenerateWiki(dataset({ chunk_count: 0, pipeline_id: 'pipeline' })),
    ).toBe(false);
  });

  it('requires an ingestion pipeline', () => {
    expect(canGenerateWiki(dataset())).toBe(false);
  });

  it('allows pipeline-backed datasets', () => {
    expect(canGenerateWiki(dataset({ pipeline_id: 'pipeline-id' }))).toBe(true);
  });

  it('ignores a blank pipeline id', () => {
    expect(canGenerateWiki(dataset({ pipeline_id: '   ' }))).toBe(false);
  });
});
