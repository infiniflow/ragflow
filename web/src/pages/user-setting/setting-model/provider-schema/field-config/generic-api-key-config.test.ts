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

import { LLMFactory } from '@/constants/llm';
import { GenericApiKeyConfig } from './generic-api-key-config';

jest.mock('@/components/dynamic-form', () => ({
  FormFieldType: {
    Password: 'password',
    Text: 'text',
  },
}));

describe('GenericApiKeyConfig base_url placeholder', () => {
  const placeholder = GenericApiKeyConfig.fields.find(
    (field) => field.name === 'base_url',
  )?.placeholder as (factory?: string) => string;

  it.each([
    [LLMFactory.Anthropic, 'anthropicBaseUrlPlaceholder'],
    [LLMFactory.MiniMax, 'minimaxBaseUrlPlaceholder'],
    [LLMFactory.OpenAI, 'openaiBaseUrlPlaceholder'],
  ])('uses the %s placeholder', (factory, expected) => {
    expect(placeholder(factory)).toBe(expected);
  });
});
