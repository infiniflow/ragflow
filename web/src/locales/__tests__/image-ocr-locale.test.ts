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

import en from '../en';
import ja from '../ja';
import ko from '../ko';
import tr from '../tr';
import zh from '../zh';

const locales = [
  { name: 'en', flow: en.translation.flow, label: 'OCR model' },
  { name: 'zh', flow: zh.translation.flow, label: 'OCR 模型' },
  { name: 'ja', flow: ja.translation.flow, label: 'OCRモデル' },
  { name: 'ko', flow: ko.translation.flow, label: 'OCR 모델' },
  { name: 'tr', flow: tr.translation.flow, label: 'OCR modeli' },
];

const staleKeys = [
  'imageOcrDeepDoc',
  'imageOcrDeepDocDescription',
  'imageOcrExternal',
  'imageOcrExternalDescription',
  'imageOcrModel',
  'imageOcrLocal',
  'imageOcrModelTip',
];

describe('image OCR parser locale consistency', () => {
  it.each(locales)(
    '$name labels the model tree, not a parse method',
    ({ flow, label }) => {
      expect(flow.imageOcrParsingMethod).toBe(label);
    },
  );

  it.each(locales)(
    '$name tip no longer describes the engine radio',
    ({ flow }) => {
      expect(flow.imageOcrParsingMethodTip).not.toContain('PaddleOCR');
      expect(flow.imageOcrParsingMethodTip).not.toContain('keeps this choice');
      expect(flow.imageOcrParsingMethodTip).not.toContain('保持');
      expect(flow.imageOcrParsingMethodTip).not.toContain('유지');
    },
  );

  it.each(locales)(
    '$name no-models hint does not mention PaddleOCR',
    ({ flow }) => {
      expect(flow.imageOcrNoModels).not.toContain('PaddleOCR');
    },
  );

  it.each(locales)(
    '$name has no keys for the removed engine radio',
    ({ flow }) => {
      for (const key of staleKeys) {
        expect(flow).not.toHaveProperty(key);
      }
    },
  );
});
