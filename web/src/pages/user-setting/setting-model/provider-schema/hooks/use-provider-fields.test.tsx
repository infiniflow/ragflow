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

import { LLMFactory } from '@/constants/llm';

import { useProviderFields } from './use-provider-fields';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

const renderFields = (urlHint?: string) =>
  renderHook(() =>
    useProviderFields({
      llmFactory: LLMFactory.Ollama,
      hideWhenInstanceExists: () => false,
      urlHint,
    }),
  ).result.current.fields;

const placeholderOf = (fields: unknown[], name: string) =>
  (fields as { name: string; placeholder?: string }[]).find(
    (field) => field.name === name,
  )?.placeholder;

describe('provider endpoint placeholder', () => {
  it('shows the catalog url_hint instead of the generic hint', () => {
    expect(
      placeholderOf(
        renderFields('http://host.docker.internal:11434'),
        'base_url',
      ),
    ).toBe('http://host.docker.internal:11434');
  });

  it('falls back to the i18n hint when the catalog has no url_hint', () => {
    expect(placeholderOf(renderFields(), 'base_url')).toBe(
      'baseUrlNameMessage',
    );
  });

  it('never leaks url_hint into other fields', () => {
    expect(
      placeholderOf(
        renderFields('http://host.docker.internal:11434'),
        'api_key',
      ),
    ).toBe('apiKeyMessage');
  });
});

it('creates a XiaomiOCR instance with a required endpoint and no API key', () => {
  const baseUrl = 'http://localhost:8000/v1';
  const { config, fields } = renderHook(() =>
    useProviderFields({
      llmFactory: LLMFactory.XiaomiOCR,
      hideWhenInstanceExists: () => true,
      urlHint: 'http://host.docker.internal:8000/v1',
    }),
  ).result.current;

  const endpoint = fields.find((field) => field.name === 'base_url');
  expect(endpoint).toMatchObject({
    required: true,
    placeholder: 'http://host.docker.internal:8000/v1',
  });
  expect(endpoint?.shouldRender?.({})).toBe(true);
  expect(fields.find((field) => field.name === 'api_key')?.required).toBe(
    false,
  );
  expect(
    config.submitTransform?.({ instance_name: 'local', base_url: baseUrl }),
  ).toMatchObject({
    llm_factory: LLMFactory.XiaomiOCR,
    base_url: baseUrl,
    api_key: '',
  });
});

it('verifies and saves the selected Lingee-OCR deployment as OCR', () => {
  const { config, fields, hasModelNameField } = renderHook(() =>
    useProviderFields({
      llmFactory: LLMFactory.LingeeOCR,
      hideWhenInstanceExists: () => true,
      urlHint: 'http://host.docker.internal:18000/v1',
    }),
  ).result.current;
  const values = {
    instance_name: 'lingee',
    base_url: 'http://host.docker.internal:18000',
    model_info: [{ model_name: 'Lingee-OCR', model_type: ['ocr'] }],
  };
  expect(hasModelNameField).toBe(true);
  expect(fields.find((field) => field.name === 'base_url')).toMatchObject({
    required: true,
    placeholder: 'http://host.docker.internal:18000/v1',
  });
  expect(fields.find((field) => field.name === 'api_key')?.required).toBe(
    false,
  );
  expect(
    config.verifyTransform?.({ ...values, api_key: 'lingee-key' }),
  ).toMatchObject({
    apiKey: 'lingee-key',
    baseUrl: values.base_url,
    modelInfo: values.model_info,
  });
  expect(config.submitTransform?.(values)).toMatchObject({
    ...values,
    llm_factory: 'Lingee-OCR',
    api_key: '',
  });
});

it('verifies and saves the selected OvisOCR3 deployment as OCR', () => {
  const { config, fields, hasModelNameField } = renderHook(() =>
    useProviderFields({
      llmFactory: LLMFactory.OvisOCR3,
      hideWhenInstanceExists: () => true,
    }),
  ).result.current;
  const values = {
    instance_name: 'local',
    base_url: 'http://localhost:8000/v1',
    model_info: [{ model_name: 'ovis-local', model_type: ['ocr'] }],
  };
  expect(hasModelNameField).toBe(true);
  expect(fields.find((field) => field.name === 'base_url')?.required).toBe(
    true,
  );
  expect(fields.find((field) => field.name === 'api_key')?.required).toBe(
    false,
  );
  expect(
    config.verifyTransform?.({ ...values, api_key: 'test-key' }),
  ).toMatchObject({
    apiKey: 'test-key',
    baseUrl: values.base_url,
    modelInfo: values.model_info,
  });
  expect(config.submitTransform?.(values)).toMatchObject({
    ...values,
    llm_factory: 'OvisOCR3',
    api_key: '',
  });
});
