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

import { ParseType } from '@/constants/knowledge';
import type { DSLComponents } from '@/interfaces/database/agent';
import { extendChunkerImageSchema } from '@/components/chunker-image-schema';
import { applyExtractorDefinition } from '@/ee/utils/extractor-params-private';
import isPlainObject from 'lodash/isPlainObject';
import { Operator } from '@/constants/agent';
import {
  initialCompilationValues,
  initialGeneralChunkerValues,
  initialParserValues,
  initialTableChunkerValues,
  initialTitleChunkerValues,
  initialTokenChunkerValues,
  initialTokenizerValues,
} from '@/pages/agent/constant/pipeline';
import { buildCompilationFormSchema } from '@/pages/agent/form/compilation-form';
import { FormSchema as ExtractorFormSchema } from '@/pages/agent/form/extractor-form';
import { FormSchema as ParserFormSchema } from '@/pages/agent/form/parser-form';
import { buildTableChunkerFormSchema } from '@/pages/agent/form/table-chunker-form';
import { FormSchema as TitleChunkerFormSchema } from '@/pages/agent/form/title-chunker-form';
import { FormSchema as TokenChunkerFormSchema } from '@/pages/agent/form/token-chunker-form';
import { FormSchema as TokenizerFormSchema } from '@/pages/agent/form/tokenizer-form';
import { getOperatorType } from '@/utils/pipeline-operator';
import type { TFunction } from 'i18next';
import { z } from 'zod';

function getOperatorFormSchema(operatorType: Operator, t: TFunction) {
  switch (operatorType) {
    case Operator.Parser:
      return ParserFormSchema;
    case Operator.TokenChunker:
    case Operator.GeneralChunker:
      return TokenChunkerFormSchema;
    case Operator.OneChunker:
    case Operator.PageChunker:
    case Operator.GroupTitleChunker:
    case Operator.HierarchyTitleChunker:
    case Operator.QAChunker:
      return extendChunkerImageSchema(z.object({}));
    case Operator.TitleChunker:
    case Operator.ManualChunker:
      return TitleChunkerFormSchema;
    case Operator.TableChunker:
      return buildTableChunkerFormSchema(t);
    case Operator.Extractor:
      return ExtractorFormSchema;
    case Operator.Compiler:
      return buildCompilationFormSchema(t);
    case Operator.Tokenizer:
      return TokenizerFormSchema;
    default:
      return undefined;
  }
}

function getOperatorInitialValues(operatorType: Operator) {
  switch (operatorType) {
    case Operator.Parser:
      return initialParserValues;
    case Operator.TokenChunker:
      return initialTokenChunkerValues;
    case Operator.GeneralChunker:
      return initialGeneralChunkerValues;
    case Operator.TitleChunker:
    case Operator.ManualChunker:
      return initialTitleChunkerValues;
    case Operator.TableChunker:
      return initialTableChunkerValues;
    case Operator.Compiler:
      return initialCompilationValues;
    case Operator.Tokenizer:
      return initialTokenizerValues;
    default:
      return {};
  }
}

/**
 * Validates every operator config in parser_config against the owning
 * operator form's schema, so the required rules defined by the operator
 * forms also hold when the forms are submitted from an outer form (document
 * pipeline dialog, dataset setting page) whose resolver is the only one that
 * runs on submit.
 *
 * Entries may come from a saved config (never rendered in a tab) or straight
 * from an operator form, so the operator defaults are merged in first:
 * untouched tabs validate against their defaults instead of false-positive
 * missing fields, while edited tabs carry complete form values that override
 * the defaults and get genuinely validated.
 */
export function parseParserConfig(
  parserConfig: Record<string, any> | undefined,
  ctx: z.RefinementCtx,
  t: TFunction,
  components?: DSLComponents,
  builtinParserId?: string,
) {
  if (!parserConfig) {
    return;
  }

  const parsed = { ...parserConfig };
  for (const [operatorId, config] of Object.entries(parserConfig)) {
    const operatorType = getOperatorType(operatorId, components);
    if (
      operatorType === Operator.Extractor &&
      (!isPlainObject(config) || (components && !components[operatorId]))
    ) {
      delete parsed[operatorId];
      continue;
    }
    const schema = getOperatorFormSchema(operatorType, t);
    if (!schema) {
      continue;
    }

    const result = schema.safeParse({
      ...getOperatorInitialValues(operatorType),
      ...(operatorType === Operator.Extractor
        ? applyExtractorDefinition(
            config,
            components?.[operatorId]?.obj?.params,
            components ? undefined : builtinParserId,
          )
        : config),
    });
    if (result.success) {
      // The outer forms submit their resolver output. Retain model number
      // coercions even when the extractor tab has never been opened.
      if (operatorType === Operator.Extractor) parsed[operatorId] = result.data;
      continue;
    }

    for (const issue of result.error.issues) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['parser_config', operatorId, ...issue.path],
        message: issue.message,
      });
    }
  }
  return parsed;
}

export function validateParserSelection<
  T extends {
    parse_type?: ParseType;
    parser_id?: string;
    pipeline_id?: string;
    pipeline_version_id?: string;
    parser_config?: Record<string, any>;
  },
>(
  data: T,
  ctx: z.RefinementCtx,
  t: TFunction,
  missing: boolean,
  components?: DSLComponents,
) {
  const isPipeline = data.parse_type === ParseType.Pipeline;
  const field = isPipeline ? 'pipeline_id' : 'parser_id';
  const empty = data.parse_type !== undefined && !data[field]?.trim();
  if (
    empty ||
    missing ||
    (isPipeline && (!data.pipeline_version_id || !components))
  ) {
    ctx.addIssue({
      path: [field],
      message: empty
        ? t('common.pleaseSelect')
        : t('knowledgeConfiguration.parserOptionUnavailableMessage'),
      code: 'custom',
    });
    return z.NEVER;
  }
  return {
    ...data,
    parser_config: parseParserConfig(
      data.parser_config,
      ctx,
      t,
      components,
      data.parse_type === ParseType.BuiltIn ? data.parser_id : undefined,
    ),
  };
}
