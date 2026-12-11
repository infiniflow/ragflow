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

import type { IDefaultModel } from '@/interfaces/database/llm';
import { getDefaultModelIdByField } from './llm-util';

function ocrDefault(overrides: Partial<IDefaultModel> = {}): IDefaultModel {
  return {
    model_id: 'ocr-uuid-1',
    enable: true,
    model_instance: 'default',
    model_name: 'PaddleOCR',
    model_provider: 'PaddleOCR',
    model_type: 'ocr',
    ...overrides,
  };
}

describe('getDefaultModelIdByField — ocr_id', () => {
  // Happy path: an enabled OCR default resolves to its persistent model id.
  it('resolves the OCR default by the ocr_id field', () => {
    expect(getDefaultModelIdByField([ocrDefault()], 'ocr_id')).toBe(
      'ocr-uuid-1',
    );
  });

  // Corner: a model without a persistent id falls back to the composite value.
  it('falls back to the composite value when model_id is empty', () => {
    expect(
      getDefaultModelIdByField([ocrDefault({ model_id: '' })], 'ocr_id'),
    ).toBe('PaddleOCR@default@PaddleOCR');
  });

  // Error/edge: a disabled default must not be selected.
  it('returns empty when the OCR default is disabled', () => {
    expect(
      getDefaultModelIdByField([ocrDefault({ enable: false })], 'ocr_id'),
    ).toBe('');
  });

  // Adversarial: a model of a different type must not be mistaken for the OCR
  // default. A wrong implementation that ignores model_type would pass the
  // happy path but fail here.
  it('returns empty when only a non-OCR default exists', () => {
    expect(
      getDefaultModelIdByField(
        [ocrDefault({ model_type: 'chat', model_id: 'chat-uuid' })],
        'ocr_id',
      ),
    ).toBe('');
  });

  it('returns empty for an empty model list', () => {
    expect(getDefaultModelIdByField([], 'ocr_id')).toBe('');
  });

  // Regression: existing fields keep resolving after the new field is added.
  it('does not regress the existing chat and embedding fields', () => {
    const models = [
      ocrDefault({ model_type: 'chat', model_id: 'chat-uuid' }),
      ocrDefault({ model_type: 'embedding', model_id: 'embd-uuid' }),
      ocrDefault(),
    ];
    expect(getDefaultModelIdByField(models, 'llm_id')).toBe('chat-uuid');
    expect(getDefaultModelIdByField(models, 'embd_id')).toBe('embd-uuid');
    expect(getDefaultModelIdByField(models, 'ocr_id')).toBe('ocr-uuid-1');
  });
});
