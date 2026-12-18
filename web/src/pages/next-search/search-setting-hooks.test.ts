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
  SearchSettingFormSchema,
  type SearchSettingFormData,
} from './search-setting-hooks';

const ValidFormData: SearchSettingFormData = {
  name: 'Search',
  search_config: {
    kb_ids: ['dataset-id'],
    keywords_similarity_weight: 0.7,
    web_search: false,
    similarity_threshold: 0.2,
    use_kg: false,
    rerank_id: 'rerank-id',
    use_rerank: true,
    rerank_candidates_count: 100,
    summary: true,
    llm_setting: { llm_id: 'llm-id' },
    related_search: true,
    query_mindmap: true,
    doc_ids: [],
    chat_id: '',
    highlight: false,
    keyword: false,
    chat_settingcross_languages: [],
  },
};

const InvalidFormData: SearchSettingFormData = {
  ...ValidFormData,
  name: '',
  search_config: {
    ...ValidFormData.search_config,
    kb_ids: [],
    rerank_id: '',
    llm_setting: { llm_id: '' },
  },
};

describe('SearchSettingFormSchema', () => {
  it('accepts valid form data', () => {
    expect(SearchSettingFormSchema.safeParse(ValidFormData).success).toBe(true);
  });

  it('reports required-field messages', () => {
    const result = SearchSettingFormSchema.safeParse(InvalidFormData);

    expect(result.success).toBe(false);
    if (result.success) return;

    const messages = Object.fromEntries(
      result.error.issues.map((issue) => [issue.path.join('.'), issue.message]),
    );
    expect(messages).toMatchObject({
      name: 'Name is required',
      'search_config.kb_ids': 'At least one dataset is required',
      'search_config.rerank_id':
        'Rerank model is required when rerank is enabled',
      'search_config.llm_setting.llm_id':
        'Model is required when AI summary, related search, or query mindmap is enabled',
    });
  });
});
