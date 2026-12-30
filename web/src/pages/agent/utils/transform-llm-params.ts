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

import { extraExtractorParams } from '@/ee/utils/extractor-params-private';
import pick from 'lodash/pick';
import { DataOperationsFormSchemaType } from '../form/data-operations-form';
import { ExtractorFormSchemaType } from '../form/extractor-form';

// LLM setting keys LLM-backed pipeline operators (Extractor, Compiler) keep in
// their DSL params. Mirrors LlmSettingSchema (components/llm-setting-items/next)
// — duplicated here as a plain list so this module doesn't import the form
// components. repetition_penalty is left out: these operators do not forward it.
export const LlmSettingParamKeys = [
  'llm_id',
  'temperature',
  'top_p',
  'presence_penalty',
  'frequency_penalty',
  'max_tokens',
  'parameter',
  'thinking',
  'temperatureEnabled',
  'topPEnabled',
  'presencePenaltyEnabled',
  'frequencyPenaltyEnabled',
  'maxTokensEnabled',
];

// An unopened legacy node can still flow through here with flat keys
// (auto_keywords, keywords_sys_prompt, enable_metadata + metadata[],
// the transitional "metadata_config", ...). Accept them as read
// fallbacks — flat "metadata" is an array, which distinguishes it from
// the group object — but never re-emit them.
export function transformExtractorParams(
  params: ExtractorFormSchemaType,
): Record<string, any> {
  const raw = params as Record<string, any>;
  const metadataGroup =
    raw.metadata !== undefined && !Array.isArray(raw.metadata)
      ? raw.metadata
      : raw.metadata_config;

  const isMetadataEnabled =
    metadataGroup?.enabled !== undefined
      ? Boolean(metadataGroup.enabled)
      : raw.enable_metadata === 1 || raw.enable_metadata === true;

  const isSummaryEnabled =
    params.summary?.enabled !== undefined
      ? Boolean(params.summary?.enabled)
      : raw.enable_summary === 1 ||
        raw.enable_summary === true ||
        raw.field_name === 'summary';

  const metadataList =
    metadataGroup?.metadata ??
    (Array.isArray(raw.metadata) ? raw.metadata : []);
  const builtInMetadataList =
    metadataGroup?.built_in_metadata ?? raw.built_in_metadata ?? [];

  const summarySysPrompt =
    params.summary?.system_prompt ?? raw.sys_prompt ?? '';

  const keywordsTopN = params.keywords?.top_n ?? raw.auto_keywords ?? 0;
  const keywordsSysPrompt =
    params.keywords?.system_prompt ?? raw.keywords_sys_prompt ?? '';

  const questionsTopN = params.questions?.top_n ?? raw.auto_questions ?? 0;
  const questionsSysPrompt =
    params.questions?.system_prompt ?? raw.questions_sys_prompt ?? '';

  const tagsTopN = params.tags?.top_n ?? raw.auto_tags ?? 0;
  const tagFileId = params.tags?.tag_file_id ?? raw.tag_file_id ?? '';

  // The enabled switch is authoritative when the form carries it; an unopened
  // legacy node (flat keys only) derives it from top_n > 0, matching the Go
  // extractor's resolveExtractToggle.
  const isKeywordsEnabled =
    params.keywords?.enabled !== undefined
      ? Boolean(params.keywords.enabled)
      : keywordsTopN > 0;
  const isQuestionsEnabled =
    params.questions?.enabled !== undefined
      ? Boolean(params.questions.enabled)
      : questionsTopN > 0;
  const isTagsEnabled =
    params.tags?.enabled !== undefined
      ? Boolean(params.tags.enabled)
      : tagsTopN > 0;

  // The Go extractor (schema.ExtractorParam) reads only llm_id plus the
  // nested per-feature groups, so emit exactly that whitelist along with
  // the LLM settings the form defines — no legacy flat mirrors, no
  // display-only fields like outputs.
  return {
    ...pick(params, LlmSettingParamKeys),
    keywords: {
      enabled: isKeywordsEnabled,
      top_n: keywordsTopN,
      system_prompt: keywordsSysPrompt,
    },
    questions: {
      enabled: isQuestionsEnabled,
      top_n: questionsTopN,
      system_prompt: questionsSysPrompt,
    },
    tags: {
      enabled: isTagsEnabled,
      top_n: tagsTopN,
      tag_file_id: tagFileId,
    },
    summary: {
      enabled: isSummaryEnabled,
      system_prompt: summarySysPrompt,
    },
    metadata: {
      enabled: isMetadataEnabled,
      metadata: metadataList,
      built_in_metadata: builtInMetadataList,
    },
    // Sub-tasks the shared form has no control for ride through the overlay:
    // a copied canvas must keep them or the Tokenizer's configured field
    // goes stale.
    ...extraExtractorParams(raw),
  };
}

// The Compiler reads the compilation template group plus the same LLM runtime
// settings as the Extractor; display-only fields like outputs are dropped.
export function transformCompilationParams(
  params: Record<string, any>,
): Record<string, any> {
  // The Compiler reads one of its three selectors (group, template, builtin
  // compiler) plus the same LLM runtime settings as the Extractor; display-only
  // fields like outputs are dropped. All three selectors are forwarded: the node
  // clears the unused ones, and a canvas saved before builtin_compiler_id existed
  // keeps its compilation_template_id.
  return {
    compilation_template_group_id: params?.compilation_template_group_id,
    compilation_template_id: params?.compilation_template_id,
    builtin_compiler_id: params?.builtin_compiler_id,
    ...pick(params, LlmSettingParamKeys),
  };
}

export function transformDataOperationsParams(
  params: DataOperationsFormSchemaType,
) {
  return {
    ...params,
    select_keys: params?.select_keys?.map((x) => x.name),
    remove_keys: params?.remove_keys?.map((x) => x.name),
    query: params.query.map((x) => x.input),
  };
}
