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
import cloneDeep from 'lodash/cloneDeep';
import isEmpty from 'lodash/isEmpty';
import omit from 'lodash/omit';
import {
  FileTypeDefaultModelFieldMap,
  initialParserValues,
} from '../../constant/pipeline';

export function buildFieldNameWithPrefix(name: string, prefix: string) {
  return `${prefix}.${name}`;
}

// File types whose image/table blocks go through the vision model when the
// global enhancement is on. Audio is excluded: its per-setup model is an ASR
// model, not a vision one.
export const VisionEnhancementFileTypes: FileType[] = [
  FileType.PDF,
  FileType.Spreadsheet,
  FileType.Doc,
  FileType.Docx,
  FileType.TextMarkdown,
  FileType.Video,
];

export function stripRetiredParserOptions(setup: Record<string, any>) {
  if (setup?.fileFormat === FileType.TextMarkdown) {
    return omit(setup, 'remove_toc');
  }
  if (setup?.fileFormat !== FileType.Spreadsheet) return setup;

  return omit(setup, [
    'parse_method',
    'tcadp_api_key',
    'tcadp_apiserver',
    'table_result_type',
    'markdown_image_response_type',
  ]);
}

// Lifts the per-setup vision model onto the top level and migrates the image family onto its own contract:
// `ocr_enabled` replaces parse_method, and the prompt the image setup used to
// own moves into the global vlm block. Idempotent, so every boundary (form
// defaults, canvas save, dataset load) can apply it: values already carrying a
// top-level enable_vision_enhancement keep it, and per-setup leftovers are always
// stripped (except Audio's vlm, which holds the ASR model). A legacy image
// parse_method that is neither "ocr" nor empty is a VLM model reference: it
// moves onto the image setup's own image_vision_model_id, leaving the global
// vlm.llm_id untouched so families do not fight over one model, and the switch
// turns off. An invalid engine token is preserved for explicit rejection.
// The family language is dropped outright: it is not the description-language
// override (that lives on the global vlm block), and a stored value cannot be
// told apart from the hardcoded default that used to write it (issue #20727).
export function normalizeParserFormValues<T extends Record<string, any>>(
  values: T,
): T & {
  vlm: { llm_id: string; system_prompt: string; lang?: string };
  enable_vision_enhancement: boolean;
} {
  const setups = Array.isArray(values?.setups) ? values.setups : [];
  const visionSetups = setups.filter((x) =>
    VisionEnhancementFileTypes.includes(x?.fileFormat),
  );

  const imageSetup = setups.find((x) => x?.fileFormat === FileType.Image);
  // Image OCR selection is normalized to the same contract as the backend:
  // ocr_enabled (switch), parse_method (engine token), layout_recognizer
  // (instance/model ref), and image_vision_model_id (per-image VLM override).
  // A legacy parse_method that is neither empty nor "ocr" was a VLM reference;
  // it belongs on image_vision_model_id, never on the global vlm.llm_id.
  const enableVisionEnhancement =
    typeof values?.enable_vision_enhancement === 'boolean'
      ? values.enable_vision_enhancement
      : visionSetups.some((x) => !isEmpty(x?.vlm?.llm_id));

  const llmId =
    values?.vlm?.llm_id ??
    visionSetups.find((x) => !isEmpty(x?.vlm?.llm_id))?.vlm?.llm_id ??
    '';

  const nextSetups = setups.map((x) => {
    // preprocess, output_format, and suffix are retired on every family: the
    // Parser derives preprocessing from the chunker, emits JSON only, and
    // routes files by the document's own suffix, so a stored value is dead
    // config that must not survive a load/save round-trip. Per-setup vlm is
    // dead for every family except Audio, whose vlm holds the ASR model.
    if (x?.fileFormat === FileType.Audio) {
      return omit(x, ['output_format', 'preprocess', 'suffix']);
    }
    const stripped = omit(x, ['vlm', 'output_format', 'preprocess', 'suffix']);
    if (x?.fileFormat !== FileType.Image)
      return stripRetiredParserOptions(stripped);
    // Keep only the four contract fields (plus fileFormat); the family
    // language and prompt are retired — captions follow the knowledge base.
    const base = omit(stripped, [
      'lang',
      'system_prompt',
      'ocr_model_id',
      'deepdoc_instance_id',
      'parse_method',
      'ocr_enabled',
      'layout_recognizer',
      'image_vision_model_id',
    ]);
    const hasSwitch = typeof x.ocr_enabled === 'boolean';
    const method = String(x.parse_method ?? '').trim();
    const ocrModel = String(x.ocr_model_id ?? '').trim();
    const instance = String(x.deepdoc_instance_id ?? '').trim();
    const layout = String(x.layout_recognizer ?? '').trim();
    // C4: never stringify a wrong-typed reference — keep it so the schema
    // rejects it instead of persisting a fabricated model id like "123".
    // A missing field still normalizes to the empty-string default.
    const explicitVLM =
      x.image_vision_model_id === undefined
        ? ''
        : typeof x.image_vision_model_id === 'string'
          ? x.image_vision_model_id.trim()
          : x.image_vision_model_id;

    const engineTokens = ['', 'ocr', 'deepdoc', 'paddleocr'];
    const lower = method.toLowerCase();
    const isEngineToken = engineTokens.includes(lower);

    let ocrEnabled: boolean | undefined;
    let engine: string;
    let modelRef = layout;
    let perImageVLM = explicitVLM;
    if (hasSwitch) {
      ocrEnabled = x.ocr_enabled as boolean;
      // Normalize the two legitimate legacy tokens and keep the casing of
      // engine tokens canonical. Do NOT silently rewrite an invalid token to
      // deepdoc: both the schema and the backend reject it, and rewriting it
      // here would hide the contract violation from the user.
      engine =
        lower === '' || lower === 'ocr'
          ? 'deepdoc'
          : lower === 'deepdoc' || lower === 'paddleocr'
            ? lower
            : method;
    } else {
      // C5: an engine token plus a new field without the switch is rejected by
      // the backend. Do not translate the token into a fake VLM ref ("deepdoc")
      // and materialize a switch that would make the schema accept it. Leave
      // ocr_enabled undefined so the schema's missing-switch rule fires.
      // The legacy "ocr" token is NOT a unified engine token: the backend
      // accepts it as OCR-on even with a sibling reference, so keep it out of
      // this guard.
      const unifiedToken = lower === 'deepdoc' || lower === 'paddleocr';
      const needsSwitch = unifiedToken && (layout !== '' || explicitVLM !== '');
      const vlmRef =
        needsSwitch || isEmpty(method) || lower === 'ocr' ? '' : method;
      ocrEnabled = needsSwitch ? undefined : vlmRef === '';
      engine = 'deepdoc';
      if (vlmRef && !perImageVLM) perImageVLM = vlmRef;
    }
    // C6: apply the legacy ocr_model_id fallback for every no-switch setup —
    // including a genuine legacy VLM reference — so the backend's paddleocr +
    // model selection is preserved. Only an explicit-switch setup with an
    // invalid engine token is shielded from the fallback, otherwise the
    // rewrite into paddleocr would hide the backend's rejection.
    const invalidTokenWithSwitch =
      hasSwitch && !isEmpty(method) && !isEngineToken;
    if (ocrModel && !invalidTokenWithSwitch) {
      engine = 'paddleocr';
      if (!modelRef) modelRef = ocrModel;
    } else if (engine === 'deepdoc' && !modelRef) {
      modelRef = instance;
    }
    return {
      ...base,
      ocr_enabled: ocrEnabled,
      parse_method: engine,
      layout_recognizer: modelRef,
      image_vision_model_id: perImageVLM,
    };
  });

  return {
    ...values,
    vlm: {
      // Lang is an explicit user choice stored on the global vision block; an
      // empty value follows the knowledge base language. It is preserved here
      // so a saved choice survives the load/save round-trip.
      ...values?.vlm,
      llm_id: llmId,
      // Only the prompt lifts: a stored family prompt can only have come from a
      // person, because its default is empty. The old family language is not
      // lifted: its default was machine-written, so it cannot be told apart
      // from an explicit choice. See issue #20727.
      system_prompt:
        values?.vlm?.system_prompt || imageSetup?.system_prompt || '',
    },
    enable_vision_enhancement: enableVisionEnhancement,
    setups: nextSetups,
  };
}

// Builds the default setup for a file type being added to the parser form,
// prefilling the tenant default model for types that have one (audio).
export function buildInitialParserSetup(
  fileType: FileType,
  defaultModelDictionary: Record<string, string>,
) {
  const setup = initialParserValues.setups.find(
    (x) => x.fileFormat === fileType,
  );
  if (!setup) {
    return undefined;
  }

  const nextSetup = cloneDeep(setup) as Record<string, any>;
  const field = FileTypeDefaultModelFieldMap[fileType];
  const modelId = field ? defaultModelDictionary[field] : '';
  if (modelId) {
    nextSetup.vlm = { ...nextSetup.vlm, llm_id: modelId };
  }
  return nextSetup;
}

// Form values for a freshly added Parser node: every default file type with its
// tenant default model prefilled, and the global vision model prefilled from
// the tenant's image2text default (enhancement itself stays off). Only applies
// to node creation — an existing form is shown as saved, so a cleared model
// stays cleared.
export function buildInitialParserValues(
  defaultModelDictionary: Record<string, string>,
) {
  return {
    ...initialParserValues,
    vlm: {
      llm_id: defaultModelDictionary[ModelTypeToField.vlm] ?? '',
      system_prompt: '',
      lang: '',
    },
    setups: initialParserValues.setups.map(
      (setup) =>
        buildInitialParserSetup(
          setup.fileFormat as FileType,
          defaultModelDictionary,
        ) ?? setup,
    ),
  };
}
