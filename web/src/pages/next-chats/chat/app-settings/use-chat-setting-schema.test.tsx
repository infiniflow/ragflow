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

import { renderHook } from '@testing-library/react';
import { WebSearchProvider } from '@/constants/chat';
import { removeUselessFieldsFromValues } from '@/utils/form';
import { hasWebSearchProvider } from '../web-search-api-key';
import { useChatSettingSchema } from './use-chat-setting-schema';

jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: () => ({ t: (key: string) => key }),
}));
jest.mock('@/components/llm-setting-items/next', () => ({
  LlmSettingEnabledSchema: {},
  LlmSettingFieldSchema: {},
}));
jest.mock('@/components/metadata-filter', () => ({ MetadataFilterSchema: {} }));
jest.mock('@/components/rerank-candidates-count-item', () => ({
  rerankCandidatesCountSchema: {},
}));
jest.mock('@/components/rerank', () => ({ rerankFormSchema: {} }));
jest.mock('@/components/similarity-slider', () => ({
  similarityThresholdSchema: {},
  keywordsSimilarityWeightSchema: {},
}));
jest.mock('@/components/top-n-item', () => ({ topnSchema: {} }));

const DefaultSettings = {
  name: 'Search chat',
  icon: '',
  dataset_ids: [],
  llm_setting: {},
  prompt_config: {
    system: 'Answer using {knowledge}',
    parameters: [{ key: 'knowledge', optional: false }],
    quote: true,
    keyword: false,
    tts: false,
    refine_multiturn: false,
    web_search_provider: WebSearchProvider.AnySearch,
  },
};

describe('AnySearch settings schema', () => {
  it.each([undefined, '', '   ', 'anysearch-test'])(
    'preserves selected provider and optional key %p through save and reload',
    (key) => {
      const { result } = renderHook(useChatSettingSchema);
      const validated = result.current.parse({
        ...DefaultSettings,
        prompt_config: {
          ...DefaultSettings.prompt_config,
          anysearch_api_key: key,
        },
      });
      const reloaded = JSON.parse(
        JSON.stringify(
          removeUselessFieldsFromValues(validated, 'llm_setting.'),
        ),
      );
      expect(reloaded.prompt_config.web_search_provider).toBe(
        WebSearchProvider.AnySearch,
      );
      expect(reloaded.prompt_config.anysearch_api_key).toBe(key);
      expect(result.current.safeParse(reloaded).success).toBe(true);
      expect(hasWebSearchProvider(reloaded.prompt_config)).toBe(true);
    },
  );

  it('preserves explicit cleared selection and hides Internet after reload', () => {
    const { result } = renderHook(useChatSettingSchema);
    const saved = result.current.parse({
      ...DefaultSettings,
      prompt_config: {
        ...DefaultSettings.prompt_config,
        web_search_provider: '',
        anysearch_api_key: 'retained-key',
        tavily_api_key: 'retained-other-key',
      },
    });
    const reloaded = JSON.parse(JSON.stringify(saved));
    expect(reloaded.prompt_config.web_search_provider).toBe('');
    expect(hasWebSearchProvider(reloaded.prompt_config)).toBe(false);
  });

  it('still rejects a required-key provider without its own key', () => {
    const { result } = renderHook(useChatSettingSchema);
    const saved = result.current.safeParse({
      ...DefaultSettings,
      prompt_config: {
        ...DefaultSettings.prompt_config,
        web_search_provider: WebSearchProvider.Search1API,
        anysearch_api_key: 'other-provider-key',
      },
    });
    expect(saved.success).toBe(false);
    if (!saved.success) {
      expect(saved.error.issues).toContainEqual(
        expect.objectContaining({
          path: ['prompt_config', 'search1api_api_key'],
        }),
      );
    }
  });
});

describe('Octen settings schema', () => {
  it('preserves the Octen provider and key through save and reload', () => {
    const { result } = renderHook(useChatSettingSchema);
    const validated = result.current.parse({
      ...DefaultSettings,
      prompt_config: {
        ...DefaultSettings.prompt_config,
        web_search_provider: WebSearchProvider.Octen,
        octen_api_key: 'octen-test',
      },
    });
    const reloaded = JSON.parse(
      JSON.stringify(removeUselessFieldsFromValues(validated, 'llm_setting.')),
    );
    expect(reloaded.prompt_config.web_search_provider).toBe(
      WebSearchProvider.Octen,
    );
    expect(reloaded.prompt_config.octen_api_key).toBe('octen-test');
    expect(result.current.safeParse(reloaded).success).toBe(true);
    expect(hasWebSearchProvider(reloaded.prompt_config)).toBe(true);
  });

  it('rejects Octen without its own key even when another key is set', () => {
    const { result } = renderHook(useChatSettingSchema);
    const saved = result.current.safeParse({
      ...DefaultSettings,
      prompt_config: {
        ...DefaultSettings.prompt_config,
        web_search_provider: WebSearchProvider.Octen,
        tavily_api_key: 'other-provider-key',
      },
    });
    expect(saved.success).toBe(false);
    if (!saved.success) {
      expect(saved.error.issues).toContainEqual(
        expect.objectContaining({ path: ['prompt_config', 'octen_api_key'] }),
      );
    }
  });
});
