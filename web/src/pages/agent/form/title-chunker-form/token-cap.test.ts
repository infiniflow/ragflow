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

import { TitleChunkerMethod } from '../../constant/pipeline';
import { transformTitleChunkerParams } from '../../utils';
import { FormSchema } from './index';
import { transformApiResponseToForm } from './hook';

describe('title chunk token cap', () => {
  it.each([128, 512, 8000])('accepts cap %i', (cap) => {
    const values = transformApiResponseToForm({
      method: TitleChunkerMethod.Group,
      chunk_token_cap: cap,
    });
    expect(FormSchema.safeParse(values).success).toBe(true);
  });

  it.each([-1, 0, 1, 127, 8001])('rejects cap %i', (cap) => {
    const values = transformApiResponseToForm({
      method: TitleChunkerMethod.Group,
      chunk_token_cap: cap,
    });
    expect(FormSchema.safeParse(values).success).toBe(false);
  });

  it.each([false, 'many', [], {}])('rejects non-numeric cap %p', (cap) => {
    const values = transformApiResponseToForm({
      method: TitleChunkerMethod.Group,
    });
    expect(
      FormSchema.safeParse({ ...values, hierarchyChunkTokenCap: cap }).success,
    ).toBe(false);
  });

  it('defaults an absent cap to 512', () => {
    const values = transformApiResponseToForm({
      method: TitleChunkerMethod.Hierarchy,
    });
    expect(values.hierarchyChunkTokenCap).toBe(512);
    expect(values.groupChunkTokenCap).toBe(512);
    expect(
      transformTitleChunkerParams(FormSchema.parse(values)).chunk_token_cap,
    ).toBe(512);
  });
});
