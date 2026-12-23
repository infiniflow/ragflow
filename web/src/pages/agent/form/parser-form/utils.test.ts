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
import { ModelTypeToField } from '@/constants/llm';
import { initialParserValues } from '../../constant/pipeline';
import { FormSchema } from './schema';
import {
  buildInitialParserSetup,
  buildInitialParserValues,
  normalizeParserFormValues,
} from './utils';

describe('parser-form utils', () => {
  describe('buildInitialParserSetup', () => {
    it('returns a deep copy of the default setup', () => {
      const setup = buildInitialParserSetup(FileType.PDF, {});
      expect(setup?.fileFormat).toBe(FileType.PDF);
      // Mutating the copy must not touch the shared defaults
      (setup as any).pages[0].from = 5;
      expect(buildInitialParserSetup(FileType.PDF, {})?.pages?.[0].from).toBe(
        1,
      );
    });

    it('prefills the tenant default model for audio only', () => {
      const dictionary = {
        [ModelTypeToField.vlm]: 'gpt-4o@OpenAI',
        [ModelTypeToField.asr]: 'whisper@OpenAI',
      };
      // The vision model is a global parser option, so video no longer gets
      // a per-setup prefill.
      expect(buildInitialParserSetup(FileType.Video, dictionary)?.vlm).toBe(
        undefined,
      );
      expect(buildInitialParserSetup(FileType.Audio, dictionary)?.vlm).toEqual({
        llm_id: 'whisper@OpenAI',
      });
    });

    it('leaves other file types untouched even with defaults present', () => {
      const dictionary = {
        [ModelTypeToField.vlm]: 'gpt-4o@OpenAI',
        [ModelTypeToField.asr]: 'whisper@OpenAI',
      };
      expect(buildInitialParserSetup(FileType.PDF, dictionary)?.vlm).toBe(
        undefined,
      );
    });

    it('keeps the empty model id when no tenant default exists', () => {
      expect(buildInitialParserSetup(FileType.Audio, {})?.vlm).toEqual({
        llm_id: '',
      });
    });

    it('returns undefined for a file type without a default setup', () => {
      expect(buildInitialParserSetup('nope' as FileType, {})).toBeUndefined();
    });
  });

  describe('buildInitialParserValues', () => {
    it('prefills the global vision model and keeps the enhancement off', () => {
      const values = buildInitialParserValues({
        [ModelTypeToField.vlm]: 'gpt-4o@OpenAI',
        [ModelTypeToField.asr]: 'whisper@OpenAI',
      });

      expect(values.vlm).toEqual({
        llm_id: 'gpt-4o@OpenAI',
        system_prompt: '',
        lang: '',
      });
      expect(values.enable_vision_enhancement).toBe(false);

      const byFileType = new Map(
        values.setups.map((setup: any) => [setup.fileFormat, setup]),
      );
      expect(byFileType.get(FileType.Video)?.vlm).toBe(undefined);
      expect(byFileType.get(FileType.Audio)?.vlm).toEqual({
        llm_id: 'whisper@OpenAI',
      });
      expect(byFileType.get(FileType.PDF)?.vlm).toBe(undefined);
    });

    it('keeps every default file type and does not mutate the defaults', () => {
      const values = buildInitialParserValues({});
      expect(values.setups).toHaveLength(initialParserValues.setups.length);
      expect(initialParserValues.setups).toEqual(
        buildInitialParserValues({}).setups,
      );
    });

    it('does not seed retired family keys', () => {
      const values = buildInitialParserValues({});
      for (const setup of values.setups) {
        expect(setup).not.toHaveProperty('preprocess');
        expect(setup).not.toHaveProperty('output_format');
        // Audio's family vlm is the ASR model and stays; every other family
        // uses the Parser's top-level vision block.
        if ((setup as any).fileFormat !== FileType.Audio) {
          expect(setup).not.toHaveProperty('vlm');
        }
      }
    });
  });

  describe('normalizeParserFormValues', () => {
    it('lifts legacy per-setup vision values onto the top level', () => {
      const values = normalizeParserFormValues({
        setups: [
          {
            fileFormat: FileType.PDF,
            vlm: { llm_id: 'gpt-4o@OpenAI' },
          },
          { fileFormat: FileType.Audio, vlm: { llm_id: 'whisper@OpenAI' } },
        ],
      });

      expect(values.enable_vision_enhancement).toBe(true);
      expect(values.vlm).toEqual({
        llm_id: 'gpt-4o@OpenAI',
        system_prompt: '',
      });
      expect(values.setups[0]).toEqual({ fileFormat: FileType.PDF });
      // Audio keeps its per-setup ASR model.
      expect(values.setups[1]).toEqual({
        fileFormat: FileType.Audio,
        vlm: { llm_id: 'whisper@OpenAI' },
      });
    });

    it('turns the enhancement off when no setup used the vision model', () => {
      const values = normalizeParserFormValues({
        setups: [{ fileFormat: FileType.PDF }, { fileFormat: FileType.Docx }],
      });

      expect(values.enable_vision_enhancement).toBe(false);
      expect(values.vlm).toEqual({ llm_id: '', system_prompt: '' });
    });

    it('treats a non-empty per-setup model as enabled enhancement', () => {
      const values = normalizeParserFormValues({
        setups: [
          { fileFormat: FileType.Video, vlm: { llm_id: 'gpt-4o@OpenAI' } },
        ],
      });

      expect(values.enable_vision_enhancement).toBe(true);
      expect(values.vlm).toEqual({
        llm_id: 'gpt-4o@OpenAI',
        system_prompt: '',
      });
      expect(values.setups[0]).toEqual({ fileFormat: FileType.Video });
    });

    it('is idempotent on already-normalized values', () => {
      const values = {
        vlm: { llm_id: 'gpt-4o@OpenAI' },
        enable_vision_enhancement: true,
        setups: [
          {
            fileFormat: FileType.PDF,
            vlm: { llm_id: 'stale@Model' },
          },
          { fileFormat: FileType.Audio, vlm: { llm_id: 'whisper@OpenAI' } },
        ],
      };

      const normalized = normalizeParserFormValues(values);
      expect(normalized).toEqual({
        vlm: { llm_id: 'gpt-4o@OpenAI', system_prompt: '' },
        enable_vision_enhancement: true,
        setups: [
          { fileFormat: FileType.PDF },
          { fileFormat: FileType.Audio, vlm: { llm_id: 'whisper@OpenAI' } },
        ],
      });
      expect(normalizeParserFormValues(normalized)).toEqual(normalized);
    });

    it('keeps an explicitly cleared top-level model', () => {
      const values = normalizeParserFormValues({
        vlm: { llm_id: '' },
        enable_vision_enhancement: true,
        setups: [{ fileFormat: FileType.PDF, vlm: { llm_id: 'stale@Model' } }],
      });

      expect(values.vlm).toEqual({ llm_id: '', system_prompt: '' });
    });

    it('migrates a legacy image ocr parse_method onto ocr_enabled', () => {
      const normalized = normalizeParserFormValues({
        setups: [{ fileFormat: FileType.Image, parse_method: 'ocr' }],
      });
      expect(normalized.setups[0]).toEqual({
        fileFormat: FileType.Image,
        ocr_enabled: true,
        parse_method: 'deepdoc',
        layout_recognizer: '',
        image_vision_model_id: '',
      });
      // An empty parse_method also selects OCR.
      expect(
        normalizeParserFormValues({
          setups: [{ fileFormat: FileType.Image, parse_method: '' }],
        }).setups[0],
      ).toEqual({
        fileFormat: FileType.Image,
        ocr_enabled: true,
        parse_method: 'deepdoc',
        layout_recognizer: '',
        image_vision_model_id: '',
      });
    });

    it('preserves an invalid engine token instead of silently rewriting it', () => {
      // An invalid token is a contract violation that the schema and backend
      // reject. Silently rewriting it to deepdoc would hide the error, so the
      // normalizer keeps it verbatim and the global model stays untouched.
      const normalized = normalizeParserFormValues({
        vlm: { llm_id: 'qwen-vl@DashScope', system_prompt: '' },
        setups: [
          {
            fileFormat: FileType.Image,
            ocr_enabled: true,
            parse_method: 'abandoned-model@provider',
          },
        ],
      });
      expect(normalized.vlm).toEqual({
        llm_id: 'qwen-vl@DashScope',
        system_prompt: '',
      });
      expect(normalized.setups[0]).toEqual({
        fileFormat: FileType.Image,
        ocr_enabled: true,
        parse_method: 'abandoned-model@provider',
        layout_recognizer: '',
        image_vision_model_id: '',
      });
    });

    it('moves a legacy image model reference into the per-image field and leaves the global model untouched', () => {
      const normalized = normalizeParserFormValues({
        vlm: { llm_id: 'global-vlm@Provider', system_prompt: '' },
        setups: [
          { fileFormat: FileType.Image, parse_method: 'gpt-4o@OpenAI' },
          { fileFormat: FileType.PDF },
        ],
      });
      // The legacy reference was always a per-image override; hoisting it onto
      // the global model made families fight over one field. Keep the global
      // choice and store the override on the image setup itself.
      expect(normalized.vlm).toEqual({
        llm_id: 'global-vlm@Provider',
        system_prompt: '',
      });
      expect(normalized.setups[0]).toEqual({
        fileFormat: FileType.Image,
        ocr_enabled: false,
        parse_method: 'deepdoc',
        layout_recognizer: '',
        image_vision_model_id: 'gpt-4o@OpenAI',
      });
    });

    it('migrates a legacy ocr_model_id onto the paddleocr engine and keeps no retired keys', () => {
      const normalized = normalizeParserFormValues({
        setups: [
          {
            fileFormat: FileType.Image,
            ocr_enabled: true,
            ocr_model_id: 'model-b',
            deepdoc_instance_id: 'inst-42',
          },
        ],
      });
      expect(normalized.setups[0]).toEqual({
        fileFormat: FileType.Image,
        ocr_enabled: true,
        parse_method: 'paddleocr',
        layout_recognizer: 'model-b',
        image_vision_model_id: '',
      });
    });

    it('preserves new-contract fields through a load/save round-trip', () => {
      const values = {
        vlm: { llm_id: 'global-vlm@Provider', system_prompt: '' },
        setups: [
          {
            fileFormat: FileType.Image,
            ocr_enabled: false,
            parse_method: 'deepdoc',
            layout_recognizer: 'inst-1',
            image_vision_model_id: 'per-image@Provider',
          },
        ],
      };
      const normalized = normalizeParserFormValues(values);
      expect(normalized.setups[0]).toEqual(values.setups[0]);
      expect(normalizeParserFormValues(normalized)).toEqual(normalized);
    });

    it('drops a legacy image language: nothing reads it any more', () => {
      const normalized = normalizeParserFormValues({
        setups: [
          {
            fileFormat: FileType.Image,
            ocr_enabled: true,
            lang: 'French',
            system_prompt: 'Describe the chart.',
          },
        ],
      });
      expect(normalized.vlm).toEqual({
        llm_id: '',
        system_prompt: 'Describe the chart.',
      });
      // The old image language was machine-defaulted, so it cannot be lifted
      // into the explicit global vlm.lang: drop it rather than let it
      // masquerade as a user choice (issue #20727).
      expect(normalized.setups[0]).toEqual({
        fileFormat: FileType.Image,
        ocr_enabled: true,
        parse_method: 'deepdoc',
        layout_recognizer: '',
        image_vision_model_id: '',
      });
      expect(normalizeParserFormValues(normalized)).toEqual(normalized);
    });

    it('materializes the switch so it matches what the backend will run', () => {
      // An image setup with neither key runs local OCR in the backend (absent
      // parse_method falls back to the legacy inference), so the toggle must
      // read as on instead of showing an unchecked box.
      const normalized = normalizeParserFormValues({
        setups: [{ fileFormat: FileType.Image }],
      });
      expect(normalized.setups[0]).toEqual({
        fileFormat: FileType.Image,
        ocr_enabled: true,
        parse_method: 'deepdoc',
        layout_recognizer: '',
        image_vision_model_id: '',
      });
    });

    it('preserves the explicit global description language', () => {
      const normalized = normalizeParserFormValues({
        vlm: { llm_id: '', lang: 'German', system_prompt: '' },
        setups: [
          { fileFormat: FileType.Image, lang: 'French', system_prompt: 'old' },
        ],
      });
      // The global language is an explicit user choice; the family language
      // stays dropped because its old default was machine-written.
      expect(normalized.vlm).toEqual({
        llm_id: '',
        lang: 'German',
        system_prompt: 'old',
      });
      expect(normalized.setups[0]).toEqual({
        fileFormat: FileType.Image,
        ocr_enabled: true,
        parse_method: 'deepdoc',
        layout_recognizer: '',
        image_vision_model_id: '',
      });
    });

    it('leaves an existing global model untouched when the image already uses the switch', () => {
      // Migration only fires for a legacy parse_method. A normalized image
      // setup (ocr_enabled present, no parse_method) never overrides a model
      // the user chose at the top level.
      const normalized = normalizeParserFormValues({
        vlm: { llm_id: 'qwen-vl@DashScope' },
        setups: [{ fileFormat: FileType.Image, ocr_enabled: false }],
      });
      expect(normalized.vlm).toEqual({
        llm_id: 'qwen-vl@DashScope',
        system_prompt: '',
      });
      expect(normalized.setups[0]).toEqual({
        fileFormat: FileType.Image,
        ocr_enabled: false,
        parse_method: 'deepdoc',
        layout_recognizer: '',
        image_vision_model_id: '',
      });
    });

    it('is idempotent for the migrated image switch', () => {
      const once = normalizeParserFormValues({
        setups: [{ fileFormat: FileType.Image, parse_method: 'ocr' }],
      });
      expect(normalizeParserFormValues(once)).toEqual(once);
    });

    // C4: a wrong-typed reference must survive normalization so the schema
    // rejects it, instead of being stringified into a plausible model id.
    it('keeps an invalid image_vision_model_id type for schema rejection', () => {
      const normalized = normalizeParserFormValues({
        setups: [
          {
            fileFormat: FileType.Image,
            ocr_enabled: false,
            image_vision_model_id: 123,
          },
        ],
      } as any);
      expect(normalized.setups[0].image_vision_model_id).toBe(123);
      expect(FormSchema.safeParse(normalized).success).toBe(false);
    });

    // C5: an engine token plus a new field without the switch is rejected by
    // the backend; the frontend must not translate the token into a fake VLM
    // reference named 'deepdoc' and materialize a switch to pass validation.
    it('does not fabricate a VLM reference from an engine token missing the switch', () => {
      const normalized = normalizeParserFormValues({
        enable_vision_enhancement: true,
        setups: [
          {
            fileFormat: FileType.Image,
            parse_method: 'deepdoc',
            layout_recognizer: 'inst-1',
            image_vision_model_id: '',
          },
        ],
      });
      expect(normalized.setups[0].image_vision_model_id).toBe('');
      expect(normalized.setups[0].parse_method).toBe('deepdoc');
      expect(FormSchema.safeParse(normalized).success).toBe(false);
    });

    // C6: an invalid engine token must not be overwritten by the legacy
    // ocr_model_id fallback into paddleocr, which would hide the error.
    it('does not let the ocr_model_id fallback overwrite an invalid engine token', () => {
      const normalized = normalizeParserFormValues({
        setups: [
          {
            fileFormat: FileType.Image,
            ocr_enabled: true,
            parse_method: 'invalid',
            ocr_model_id: 'model-b',
          },
        ],
      } as any);
      expect(normalized.setups[0].parse_method).toBe('invalid');
      expect(FormSchema.safeParse(normalized).success).toBe(false);
    });

    // Regression: the legacy "ocr" token is not a unified engine token. A
    // no-switch setup with parse_method "ocr" must keep OCR on like the backend
    // (resolveImageEngine returns useOCR=true for "ocr"), even with a sibling
    // layout reference. The missing-switch guard applies only to deepdoc and
    // paddleocr.
    it('keeps legacy ocr setups OCR-on outside the missing-switch guard', () => {
      const normalized = normalizeParserFormValues({
        setups: [
          {
            fileFormat: FileType.Image,
            parse_method: 'ocr',
            layout_recognizer: 'inst-1',
          },
        ],
      });
      expect(normalized.setups[0]).toMatchObject({
        ocr_enabled: true,
        parse_method: 'deepdoc',
        layout_recognizer: 'inst-1',
        image_vision_model_id: '',
      });
      expect(FormSchema.safeParse(normalized).success).toBe(true);
    });

    // Regression: a no-switch legacy VLM reference with an ocr_model_id is a
    // valid combined setup — the backend keeps paddleocr + the model id. The
    // ocr_model_id fallback must apply for all no-switch legacy inputs; the
    // invalid-engine safeguard belongs only to explicit-switch setups.
    it('preserves the OCR model for a no-switch legacy VLM reference', () => {
      const normalized = normalizeParserFormValues({
        setups: [
          {
            fileFormat: FileType.Image,
            parse_method: 'gpt-4o@OpenAI',
            ocr_model_id: 'model-b',
          },
        ],
      } as any);
      expect(normalized.setups[0]).toMatchObject({
        ocr_enabled: false,
        parse_method: 'paddleocr',
        layout_recognizer: 'model-b',
        image_vision_model_id: 'gpt-4o@OpenAI',
      });
    });

    it('drops the retired per-setup preprocess, output_format and suffix from every family', () => {
      // The Parser derives preprocessing from the chunker, emits JSON only and
      // routes files by the document's own suffix, so stored legacy values are
      // dead config that must not survive a load/save round-trip.
      const normalized = normalizeParserFormValues({
        setups: [
          {
            fileFormat: FileType.PDF,
            preprocess: ['main_content'],
            output_format: 'markdown',
            suffix: ['pdf'],
          },
          {
            fileFormat: FileType.Audio,
            preprocess: ['main_content'],
            output_format: 'text',
            suffix: ['mp3'],
            vlm: { llm_id: 'whisper@OpenAI' },
          },
        ],
      });
      expect(normalized.setups[0]).toEqual({ fileFormat: FileType.PDF });
      // Audio keeps its per-setup ASR model; only the retired keys go.
      expect(normalized.setups[1]).toEqual({
        fileFormat: FileType.Audio,
        vlm: { llm_id: 'whisper@OpenAI' },
      });
    });
  });
});
