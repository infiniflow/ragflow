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

import { normalizeParserConfigForComparison } from './parser-config';

const t = ((key: string) => key) as any;

describe('normalizeParserConfigForComparison', () => {
  const defaults = {
    'Parser:parse': {
      enable_vision_enhancement: true,
      vlm: { llm_id: 'default-vlm' },
    },
  };

  it('resolves an empty parser vision model from the operator defaults', () => {
    const saved = {
      'Parser:parse': {
        enable_vision_enhancement: true,
        vlm: { llm_id: '' },
      },
    };

    const normalized = normalizeParserConfigForComparison(saved, defaults, t);

    expect(normalized['Parser:parse'].vlm.llm_id).toBe('default-vlm');
  });

  it('keeps an explicit parser vision model', () => {
    const saved = {
      'Parser:parse': {
        enable_vision_enhancement: true,
        vlm: { llm_id: 'model-B' },
      },
    };

    const normalized = normalizeParserConfigForComparison(saved, defaults, t);

    expect(normalized['Parser:parse'].vlm.llm_id).toBe('model-B');
  });
});
