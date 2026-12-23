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

import { FileType } from '@/constants/file';
import { ParserFields } from '../../constant/pipeline';
import { FormSchema } from './schema';

describe('parser FormSchema', () => {
  it.each([undefined, true, false])(
    'retains MinerU extraction switches set to %s',
    (enabled) => {
      const result = FormSchema.parse({
        setups: [
          {
            fileFormat: FileType.PDF,
            parse_method: 'mineru-model-id',
            mineru_parse_method: 'ocr',
            mineru_lang: 'Japanese',
            ...(enabled === undefined
              ? {}
              : {
                  mineru_formula_enable: enabled,
                  mineru_table_enable: enabled,
                }),
          },
        ],
      });
      expect(result.setups[0]).toMatchObject({
        mineru_parse_method: 'ocr',
        mineru_lang: 'Japanese',
      });
      if (enabled !== undefined) {
        expect(result.setups[0]).toMatchObject({
          mineru_formula_enable: enabled,
          mineru_table_enable: enabled,
        });
      }
    },
  );

  it.each(['mineru_formula_enable', 'mineru_table_enable'])(
    'rejects non-boolean %s',
    (key) => {
      for (const value of [null, 'false', 0, [], {}]) {
        const result = FormSchema.safeParse({
          setups: [{ fileFormat: FileType.PDF, [key]: value }],
        });
        expect(result.success).toBe(false);
      }
    },
  );

  it('retains and validates Unlimited-OCR-2 setup options', () => {
    const valid = FormSchema.parse({
      setups: [
        {
          fileFormat: FileType.PDF,
          unlimited_ocr_crop_mode: 'gundam',
          unlimited_ocr_no_repeat_ngram_size: 35,
          unlimited_ocr_page_guard: true,
        },
      ],
    });
    expect(valid.setups[0]).toMatchObject({
      unlimited_ocr_crop_mode: 'gundam',
      unlimited_ocr_no_repeat_ngram_size: 35,
      unlimited_ocr_page_guard: true,
    });

    for (const invalidNgram of [-1, 0, 1.5, '35']) {
      const result = FormSchema.safeParse({
        setups: [
          {
            fileFormat: FileType.PDF,
            unlimited_ocr_no_repeat_ngram_size: invalidNgram,
          },
        ],
      });
      expect(result.success).toBe(false);
    }
  });

  it('keeps the explicit image engine and model through schema save/readback', () => {
    const values = {
      setups: [
        {
          fileFormat: FileType.Image,
          ocr_enabled: true,
          parse_method: 'paddleocr',
          layout_recognizer: 'model-b',
          image_vision_model_id: '',
        },
      ],
    };
    expect(
      FormSchema.parse(JSON.parse(JSON.stringify(FormSchema.parse(values)))),
    ).toEqual(values);
  });

  it('rejects non-string image layout/model references', () => {
    expect(
      FormSchema.safeParse({
        setups: [
          {
            fileFormat: FileType.Image,
            ocr_enabled: true,
            layout_recognizer: 123,
          },
        ],
      }).success,
    ).toBe(false);
    expect(
      FormSchema.safeParse({
        setups: [
          {
            fileFormat: FileType.Image,
            ocr_enabled: false,
            image_vision_model_id: 123,
          },
        ],
      }).success,
    ).toBe(false);
  });

  it('accepts video and audio setups without a model', () => {
    const result = FormSchema.safeParse({
      setups: [{ fileFormat: FileType.Video }, { fileFormat: FileType.Audio }],
    });
    expect(result.success).toBe(true);
  });

  it('requires at least one file type', () => {
    const result = FormSchema.safeParse({ setups: [] });
    expect(result.success).toBe(false);
  });

  it('still requires fields for email', () => {
    const result = FormSchema.safeParse({
      setups: [{ fileFormat: FileType.Email }],
    });
    expect(result.success).toBe(false);

    const withFields = FormSchema.safeParse({
      setups: [
        {
          fileFormat: FileType.Email,
          fields: Object.values(ParserFields),
        },
      ],
    });
    expect(withFields.success).toBe(true);
  });

  it('rejects image OCR off without vision enhancement', () => {
    const result = FormSchema.safeParse({
      setups: [{ fileFormat: FileType.Image, ocr_enabled: false }],
      enable_vision_enhancement: false,
    });
    expect(result.success).toBe(false);
    if (!result.success) {
      expect(result.error.issues[0]?.path).toEqual([
        'setups',
        0,
        'ocr_enabled',
      ]);
    }
  });

  it('accepts image OCR off with vision enhancement on', () => {
    const result = FormSchema.safeParse({
      setups: [{ fileFormat: FileType.Image, ocr_enabled: false }],
      enable_vision_enhancement: true,
    });
    expect(result.success).toBe(true);
  });

  it('accepts image OCR on without vision enhancement', () => {
    const result = FormSchema.safeParse({
      setups: [{ fileFormat: FileType.Image, ocr_enabled: true }],
    });
    expect(result.success).toBe(true);
  });
});
