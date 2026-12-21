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
import { pickAdditionalParserSetupParams } from '@/ee/utils/parser-setup-params';
import omit from 'lodash/omit';
import { ParserFormSchemaType } from '../form/parser-form';
import { normalizeParserFormValues } from '../form/parser-form/utils';

/**
 * Serializes parser form values into per-file-family API parameters.
 * Normalizes global vision settings while preserving explicit PDF MinerU
 * controls (including false) and the independent image OCR switch/model ID.
 *
 * @param params - Parser form values, including setups and global vision options.
 * @returns File-family parameters alongside normalized global vision settings.
 */
export function transformParserParams(params: ParserFormSchemaType) {
  // Save global vision options from the normalized form alongside the
  // per-family setups, including nodes whose form has not been opened.
  const normalizedParams = normalizeParserFormValues(params);
  const setups = normalizedParams.setups.reduce<
    Record<string, ParserFormSchemaType['setups'][0]>
  >((pre, cur, index) => {
    if (cur.fileFormat) {
      let filteredSetup: Partial<
        Omit<ParserFormSchemaType['setups'][0], 'pages'> & {
          two_column_check: boolean;
          enable_multi_column: boolean;
          pages: number[][];
        }
      > = {};

      switch (cur.fileFormat) {
        case FileType.PDF:
          // A switch the form never touched has no value of its own, and an
          // undefined one drops out of the saved JSON. Writing it out keeps the
          // key on both sides, so the saved values can be compared with the ones
          // the form started from: without the key, a switch nobody touched
          // cannot be told apart from one the user turned on - which is how
          // turning multi-column detection on went unrecorded.
          //
          // The written value is the one the parser itself uses when the key is
          // absent, so the explicit value never turns a default on or off: the
          // MinerU extraction switches and the page guard are enabled by default
          // (`readMinerUExtractionOptions`, `getBoolOr(..., true)`), everything
          // else - the template-baked remove_toc / enable_multi_column included,
          // since a template that bakes `true` carries the key on its node - is
          // off.
          filteredSetup = {
            ...filteredSetup,
            parse_method: cur.parse_method,
            layout_recognizer: cur.layout_recognizer,
            mineru_parse_method: cur.mineru_parse_method,
            mineru_lang: cur.mineru_lang,
            mineru_formula_enable: cur.mineru_formula_enable ?? true,
            mineru_table_enable: cur.mineru_table_enable ?? true,
            unlimited_ocr_crop_mode: cur.unlimited_ocr_crop_mode,
            unlimited_ocr_no_repeat_ngram_size:
              cur.unlimited_ocr_no_repeat_ngram_size,
            unlimited_ocr_page_guard: cur.unlimited_ocr_page_guard ?? true,
            lang: cur.lang,
            enable_multi_column: cur.enable_multi_column || false,
            remove_toc: cur.remove_toc || false,
            remove_header_footer: cur.remove_header_footer || false,
            pages: cur.pages?.map((x) => [x.from, x.to]) ?? [],
          };
          // Only include TCADP parameters if TCADP Parser is selected
          if (cur.parse_method?.toLowerCase() === 'tcadp parser') {
            filteredSetup.table_result_type = cur.table_result_type;
            filteredSetup.markdown_image_response_type =
              cur.markdown_image_response_type;
          }
          break;
        case FileType.Spreadsheet:
          filteredSetup = {
            ...filteredSetup,
            parse_method: cur.parse_method,
            ...pickAdditionalParserSetupParams(cur),
          };
          // Only include TCADP parameters if TCADP Parser is selected
          if (cur.parse_method?.toLowerCase() === 'tcadp parser') {
            filteredSetup.table_result_type = cur.table_result_type;
            filteredSetup.markdown_image_response_type =
              cur.markdown_image_response_type;
          }
          break;
        case FileType.PowerPoint:
          filteredSetup = {
            ...filteredSetup,
            parse_method: cur.parse_method,
          };
          // Only include TCADP parameters if TCADP Parser is selected
          if (cur.parse_method?.toLowerCase() === 'tcadp parser') {
            filteredSetup.table_result_type = cur.table_result_type;
            filteredSetup.markdown_image_response_type =
              cur.markdown_image_response_type;
          }
          break;
        case FileType.Image:
          // The unified image contract must survive the save boundary. This is
          // a whitelist serializer: every contract field has to be listed here
          // or it is silently dropped after the form writes it.
          filteredSetup = {
            ...filteredSetup,
            ocr_enabled: cur.ocr_enabled || false,
            parse_method: cur.parse_method,
            layout_recognizer: cur.layout_recognizer,
            image_vision_model_id: cur.image_vision_model_id,
          };
          break;
        case FileType.Email:
          filteredSetup = {
            ...filteredSetup,
            fields: cur.fields,
          };
          break;
        case FileType.Doc:
          filteredSetup = {
            ...filteredSetup,
            remove_header_footer: cur.remove_header_footer || false,
          };
          break;
        case FileType.Docx:
          filteredSetup = {
            ...filteredSetup,
            remove_header_footer: cur.remove_header_footer || false,
          };
          break;
        case FileType.Html:
          filteredSetup = {
            ...filteredSetup,
            remove_header_footer: cur.remove_header_footer || false,
          };
          break;
        case FileType.Audio:
          // Audio keeps its own per-setup model: it is an ASR model, not the
          // shared vision one.
          filteredSetup = {
            ...filteredSetup,
            vlm: { llm_id: cur.vlm?.llm_id },
          };
          break;
        default:
          filteredSetup = pickAdditionalParserSetupParams(cur);
          break;
      }

      pre[cur.fileFormat] = {
        ...filteredSetup,
        order_index: index,
      } as any;
    }
    return pre;
  }, {});

  // Flatten the setups map into the top-level params.
  return { ...omit(normalizedParams, ['setups']), ...setups };
}
