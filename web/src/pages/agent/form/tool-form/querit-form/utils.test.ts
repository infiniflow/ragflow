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
  deserializeQueritAgentFormValues,
  validateQueritAgentFormValuesForPersistence,
} from './utils';

describe('Querit Agent form persistence', () => {
  it('rehydrates persisted string arrays for the embedded form', () => {
    expect(
      deserializeQueritAgentFormValues({
        api_key: '',
        count: 5,
        chunks_per_doc: 2,
        site_include: ['docs.example.com'],
        site_exclude: ['spam.example.com'],
        time_range: 'w1',
        country_include: ['united states'],
        language_include: ['en'],
      }),
    ).toMatchObject({
      site_include: [{ value: 'docs.example.com' }],
      site_exclude: [{ value: 'spam.example.com' }],
      country_include: [{ value: 'united states' }],
      language_include: [{ value: 'en' }],
    });
  });

  it('normalizes valid values without persisting a runtime query', () => {
    expect(
      validateQueritAgentFormValuesForPersistence({
        api_key: 'secret',
        query: 'must-not-be-persisted',
        count: '5',
        chunks_per_doc: '2',
        site_include: [{ value: ' docs.example.com ' }],
        site_exclude: [],
        time_range: 'w1',
        country_include: [{ value: ' united states ' }],
        language_include: [{ value: ' en ' }],
      }),
    ).toEqual({
      api_key: 'secret',
      count: 5,
      chunks_per_doc: 2,
      site_include: ['docs.example.com'],
      site_exclude: [],
      time_range: 'w1',
      country_include: ['united states'],
      language_include: ['en'],
    });
  });

  it('does not produce persisted values when the embedded form is invalid', () => {
    expect(
      validateQueritAgentFormValuesForPersistence({
        api_key: '',
        count: 0,
        chunks_per_doc: 3,
        site_include: [],
        site_exclude: [],
        time_range: '',
        country_include: [],
        language_include: [],
      }),
    ).toBeUndefined();
  });
});
