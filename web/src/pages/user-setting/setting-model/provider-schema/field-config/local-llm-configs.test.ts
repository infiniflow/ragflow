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
import { LIST_MODEL_PROVIDERS } from '../constants';
import { LocalLlmConfigs } from './local-llm-configs';

jest.mock('@/components/dynamic-form', () => ({
  FormFieldType: {
    Password: 'password',
    Switch: 'switch',
    Text: 'text',
  },
}));

describe('FunASR local provider configuration', () => {
  it('uses the model picker backed by the FunASR models endpoint', () => {
    expect(LIST_MODEL_PROVIDERS.has(LLMFactory.FunASR)).toBe(true);
  });

  it('registers an optional-key local endpoint with the FunASR default URL', () => {
    const config = LocalLlmConfigs[LLMFactory.FunASR];

    expect(config).toMatchObject({
      llmFactory: LLMFactory.FunASR,
      title: 'FunASR',
      docLink: 'https://github.com/modelscope/FunASR',
    });
    expect(
      config.fields.find((field) => field.name === 'base_url'),
    ).toMatchObject({
      required: true,
      defaultValue: 'http://localhost:8000/v1',
    });
    expect(
      config.fields.find((field) => field.name === 'api_key'),
    ).toMatchObject({
      required: false,
    });
  });
});

describe('MWS provider configuration', () => {
  it('uses dynamic model discovery', () => {
    expect(LIST_MODEL_PROVIDERS.has(LLMFactory.MWS)).toBe(true);
  });

  it('requires a project API URL and Token', () => {
    const config = LocalLlmConfigs[LLMFactory.MWS];

    expect(config).toMatchObject({
      llmFactory: LLMFactory.MWS,
      title: 'MWS',
      docLink:
        'https://mws.ru/docs/cloud-platform/gpt/general/inference-text.html',
    });
    expect(
      config.fields.find((field) => field.name === 'instance_name'),
    ).toMatchObject({ label: 'instanceName', required: true });
    expect(
      config.fields.find((field) => field.name === 'base_url'),
    ).toMatchObject({ label: 'mwsApiUrl', required: true });
    expect(
      config.fields.find((field) => field.name === 'api_key'),
    ).toMatchObject({ label: 'mwsToken', required: true });
    expect(config.fields.some((field) => field.name === 'provider_order')).toBe(
      false,
    );

    expect(
      config.submitTransform?.({
        instance_name: 'mws-project',
        base_url: 'https://gpt.mwsapis.ru/projects/demo',
        api_key: 'token',
        model_info: [],
      }),
    ).toMatchObject({
      instance_name: 'mws-project',
      llm_factory: LLMFactory.MWS,
      base_url: 'https://gpt.mwsapis.ru/projects/demo',
      api_key: 'token',
    });
  });
});

describe('Lingee-OCR local provider configuration', () => {
  it('uses the static model picker and requires a custom self-hosted endpoint', () => {
    expect(LIST_MODEL_PROVIDERS.has(LLMFactory.LingeeOCR)).toBe(true);
    const config = LocalLlmConfigs[LLMFactory.LingeeOCR];

    expect(config).toMatchObject({
      llmFactory: LLMFactory.LingeeOCR,
      title: 'Lingee-OCR',
    });
    expect(
      config.fields.find((field) => field.name === 'base_url'),
    ).toMatchObject({ required: true, label: 'addLlmBaseUrl' });
    expect(
      config.fields.find((field) => field.name === 'api_key'),
    ).toMatchObject({ required: false });
    expect(
      config.submitTransform?.({
        instance_name: 'lingee',
        base_url: 'http://host.docker.internal:18000',
        model_info: [{ model_name: 'Lingee-OCR', model_type: ['ocr'] }],
      }),
    ).toMatchObject({
      instance_name: 'lingee',
      llm_factory: LLMFactory.LingeeOCR,
      base_url: 'http://host.docker.internal:18000',
      api_key: '',
      model_info: [{ model_name: 'Lingee-OCR', model_type: ['ocr'] }],
    });
  });
});
