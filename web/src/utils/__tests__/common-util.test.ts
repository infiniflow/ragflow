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

import { convertTheKeysOfTheObjectToSnake } from '../common-util';

// The request interceptors run this over every payload and params object,
// so shapes other than a plain object must not be mangled on the way out.
describe('convertTheKeysOfTheObjectToSnake', () => {
  it('snake_cases plain-object keys and keeps excluded fields verbatim', () => {
    expect(
      convertTheKeysOfTheObjectToSnake({
        datasetId: '1',
        mcpServers: { local: {} },
      }),
    ).toEqual({ dataset_id: '1', mcpServers: { local: {} } });
  });

  it('keeps an array body an array, converting each element', () => {
    expect(
      convertTheKeysOfTheObjectToSnake([
        { datasetId: '1' },
        { datasetId: '2' },
      ]),
    ).toEqual([{ dataset_id: '1' }, { dataset_id: '2' }]);
    expect(convertTheKeysOfTheObjectToSnake(['a', 'b'])).toEqual(['a', 'b']);
  });

  it('passes non-plain values through instead of collapsing them to {}', () => {
    const date = new Date(0);
    expect(convertTheKeysOfTheObjectToSnake(date)).toBe(date);
    const formData = new FormData();
    expect(convertTheKeysOfTheObjectToSnake(formData)).toBe(formData);
  });

  it('passes primitives and null through unchanged', () => {
    expect(convertTheKeysOfTheObjectToSnake(null)).toBeNull();
    expect(convertTheKeysOfTheObjectToSnake(undefined)).toBeUndefined();
    expect(convertTheKeysOfTheObjectToSnake('text')).toBe('text');
  });
});
