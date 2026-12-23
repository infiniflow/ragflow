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

import type { DSLComponents } from '@/interfaces/database/agent';
import { applyExtractorDefinition } from '@/ee/utils/extractor-params-private';
import { Languages } from '@/components/cross-language-form-field';
import { ParseDocumentType } from '@/components/layout-recognize-form-field';
import { Operator } from '@/constants/agent';
import { FileType } from '@/constants/file';
import { normalizeParserFormValues } from '@/pages/agent/form/parser-form/utils';
import { transformApiResponseToForm } from '@/pages/agent/form/title-chunker-form/hook';
import {
  getOperatorType,
  normalizeOperatorForm,
  transformExtractorConfigToForm,
  transformFormConfigToApi,
} from '@/utils/pipeline-operator';
import type { TFunction } from 'i18next';

export function normalizeParserConfigForComparison(
  config: Record<string, any> | undefined,
  operatorDefaults: Record<string, any>,
  t: TFunction,
  components?: DSLComponents,
) {
  const entries = Object.entries({ ...operatorDefaults, ...config })
    .filter(([operatorId]) => operatorId.includes(':'))
    .map(([operatorId, values]) => {
      const operatorType = getOperatorType(operatorId, components);
      let normalized = normalizeOperatorForm(operatorType, values);

      // Mirror initialization performed inside the operator forms, including
      // defaults that their mounted controls write back without user edits.
      if (operatorType === Operator.Parser) {
        normalized = normalizeParserFormValues(normalized);
        // An empty saved model resolves to the workspace default at parse time.
        // Use the resolved default in the comparison so merely displaying it
        // does not register as a parser-settings change.
        if (!normalized.vlm?.llm_id) {
          const defaultVisionModel = operatorDefaults[operatorId]?.vlm?.llm_id;
          if (defaultVisionModel) {
            normalized.vlm = {
              ...normalized.vlm,
              llm_id: defaultVisionModel,
            };
          }
        }
        normalized.setups = normalized.setups.map(
          (setup: Record<string, any>) => {
            const next = { ...setup };
            if (
              setup.fileFormat === FileType.PDF &&
              setup.parse_method &&
              ![
                ParseDocumentType.DeepDOC,
                ParseDocumentType.PlainText,
                ParseDocumentType.TCADPParser,
              ].includes(setup.parse_method) &&
              !setup.lang
            ) {
              next.lang = Languages[0];
            }
            if (
              [
                FileType.PDF,
                FileType.Spreadsheet,
                FileType.PowerPoint,
              ].includes(setup.fileFormat) &&
              setup.parse_method === ParseDocumentType.TCADPParser
            ) {
              next.table_result_type ||= '1';
              next.markdown_image_response_type ||= '1';
            }
            return next;
          },
        );
      } else if (operatorType === Operator.Extractor) {
        normalized = transformExtractorConfigToForm(
          applyExtractorDefinition(normalized, operatorDefaults[operatorId]),
        );
        for (const feature of ['keywords', 'questions', 'summary']) {
          normalized[feature] = {
            ...normalized[feature],
            system_prompt:
              normalized[feature]?.system_prompt ||
              t(`flow.prompts.system.${feature}`),
          };
        }
      } else if (
        operatorType === Operator.TitleChunker ||
        operatorType === Operator.ManualChunker
      ) {
        normalized = transformApiResponseToForm(normalized);
        if (operatorType === Operator.ManualChunker) {
          normalized.method = 'group';
        }
      }

      return [operatorId, transformFormConfigToApi(operatorType, normalized)];
    });

  // Registered optional controls can add undefined properties. Compare the
  // serialized settings sent to the API, where those properties are omitted.
  return JSON.parse(JSON.stringify(Object.fromEntries(entries)));
}
