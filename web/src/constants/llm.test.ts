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

import { FieldToModelType, ModelTypeToField } from './llm';

describe('default model field/type mappings', () => {
  // The OCR default-model slot is backed end-to-end by `ocr_id` / model type
  // `ocr`. Both directions must exist: the dictionary builder reads
  // ModelTypeToField, while the value resolver reads FieldToModelType.
  it('maps ocr_id to ocr and back', () => {
    expect(FieldToModelType['ocr_id']).toBe('ocr');
    expect(ModelTypeToField['ocr']).toBe('ocr_id');
  });

  // Adversarial: adding only one direction satisfies a single lookup but
  // breaks the other. Round-tripping every declared pair makes a one-sided
  // addition falsifiable.
  it('round-trips every declared pair through both mappings', () => {
    for (const [type, field] of Object.entries(ModelTypeToField)) {
      expect(FieldToModelType[field]).toBe(type);
    }
    for (const [field, type] of Object.entries(FieldToModelType)) {
      expect(ModelTypeToField[type]).toBe(field);
    }
  });

  // Regression: the eight slots that already exist must keep their mappings
  // unchanged when a new slot is added.
  it('keeps the pre-existing default-model mappings intact', () => {
    expect(FieldToModelType).toMatchObject({
      llm_id: 'chat',
      decision_id: 'decision',
      embd_id: 'embedding',
      scoring_id: 'scoring',
      img2txt_id: 'vlm',
      asr_id: 'asr',
      rerank_id: 'rerank',
      tts_id: 'tts',
    });
    expect(ModelTypeToField).toMatchObject({
      chat: 'llm_id',
      decision: 'decision_id',
      embedding: 'embd_id',
      scoring: 'scoring_id',
      vlm: 'img2txt_id',
      asr: 'asr_id',
      rerank: 'rerank_id',
      tts: 'tts_id',
    });
  });
});
