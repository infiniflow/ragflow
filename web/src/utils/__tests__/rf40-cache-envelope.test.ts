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

import { getCachedLlmList } from '../llm-cache';
describe('model cache envelope', () => {
  beforeEach(() => {
    localStorage.clear();
    jest.useFakeTimers();
    jest.setSystemTime(new Date('2026-10-10T12:00:00Z'));
  });
  afterEach(() => {
    localStorage.clear();
    jest.useRealTimers();
  });
  test.each([
    null,
    'oops',
    { data: {} },
    { timestamp: 'invalid', data: {} },
    { timestamp: Date.now(), data: [] },
    { timestamp: Date.now(), data: 'oops' },
  ])('rejects malformed cache %p', (cache) => {
    localStorage.setItem('ragflow_llm_list_cache', JSON.stringify(cache));
    expect(getCachedLlmList()).toBeNull();
    expect(localStorage.getItem('ragflow_llm_list_cache')).toBeNull();
  });
  test('returns a valid fresh model list', () => {
    const data = { OpenAI: { llm: [{ name: 'example' }] } };
    localStorage.setItem(
      'ragflow_llm_list_cache',
      JSON.stringify({ timestamp: Date.now(), data }),
    );
    expect(getCachedLlmList()).toEqual(data);
  });
  test('removes expired model lists', () => {
    localStorage.setItem(
      'ragflow_llm_list_cache',
      JSON.stringify({ timestamp: Date.now() - 300001, data: {} }),
    );
    expect(getCachedLlmList()).toBeNull();
    expect(localStorage.getItem('ragflow_llm_list_cache')).toBeNull();
  });
});
