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

import { WebSearchProvider } from '@/constants/chat';
import { buildChatSettingFormSchema } from './use-chat-setting-schema';

const t = (key: string) => key;

const BaseValues = {
  name: 'assistant',
  icon: '',
  dataset_ids: [] as string[],
  prompt_config: {
    quote: true,
    keyword: false,
    tts: false,
    refine_multiturn: true,
    system: 'Answer using {knowledge}',
    parameters: [] as Array<{ key: string; optional: boolean }>,
  },
  rerank_candidates_count: 64,
  similarity_threshold: 0.2,
  keywords_similarity_weight: 0.8,
  llm_setting: {},
  meta_data_filter: { method: 'disabled', manual: [] },
};

function parseSettings(
  promptConfig: Record<string, unknown> = {},
  overrides: Record<string, unknown> = {},
) {
  const schema = buildChatSettingFormSchema(t);
  return schema.safeParse({
    ...BaseValues,
    ...overrides,
    prompt_config: { ...BaseValues.prompt_config, ...promptConfig },
  });
}

describe('buildChatSettingFormSchema', () => {
  it.each([0, 1024])(
    'preserves a knowledge budget of %i when saving other settings',
    (budget) => {
      const result = parseSettings(
        { knowledge_compression_tokens: budget },
        { name: 'Renamed' },
      );
      expect(result.data?.prompt_config).toMatchObject({
        knowledge_compression_tokens: budget,
      });
    },
  );

  it('rejects a blank system prompt', () => {
    const result = parseSettings({ system: '' });
    expect(result.success).toBe(false);
    expect(result.error?.issues).toContainEqual(
      expect.objectContaining({
        path: ['prompt_config', 'system'],
        message: 'systemMessage',
      }),
    );
  });

  it('flags a system prompt missing {knowledge} when datasets are selected', () => {
    const result = parseSettings(
      { system: 'answer the question' },
      { dataset_ids: ['kb1'] },
    );
    expect(result.success).toBe(false);
    expect(result.error?.issues).toContainEqual(
      expect.objectContaining({
        path: ['prompt_config', 'system'],
        message: 'knowledgePlaceholderMessage',
      }),
    );
  });

  it('rejects blank variable keys', () => {
    const parameters = [{ key: '', optional: true }];
    const result = parseSettings({ parameters });
    expect(result.success).toBe(false);
    expect(result.error?.issues).toContainEqual(
      expect.objectContaining({
        path: ['prompt_config', 'parameters', 0, 'key'],
        message: 'variableKeyMessage',
      }),
    );
  });

  it('requires the web search API key', () => {
    const result = parseSettings({
      web_search_provider: WebSearchProvider.Tavily,
    });
    expect(result.success).toBe(false);
    expect(result.error?.issues).toContainEqual(
      expect.objectContaining({
        path: ['prompt_config', 'tavily_api_key'],
        message: 'webSearchApiKeyRequired',
      }),
    );
  });

  it('keeps agentic_rag through parsing instead of stripping it', () => {
    const agenticRag = {
      content: 'custom template',
      tools: ['grep_chunks', 'list_chunks'],
    };
    const result = parseSettings({ agentic_rag: agenticRag });
    expect(result.success).toBe(true);
    expect(result.data?.prompt_config.agentic_rag).toEqual(agenticRag);
  });

  it('rejects agentic templates longer than 32768 characters', () => {
    const result = parseSettings({
      agentic_rag: { content: 'x'.repeat(32769) },
    });
    expect(result.success).toBe(false);
    expect(result.error?.issues).toContainEqual(
      expect.objectContaining({
        path: ['prompt_config', 'agentic_rag', 'content'],
        message: 'agenticTemplateTooLong',
      }),
    );
  });
});
