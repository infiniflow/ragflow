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

// src/pages/next-search/search-setting-hooks.ts

import {
  LLMIdFormField,
  LlmSettingEnabledSchema,
  LlmSettingFieldSchema,
} from '@/components/llm-setting-items/next';
import { MetadataFilterSchema } from '@/components/metadata-filter';
import { ModelTypeMap } from '@/components/model-tree-select';
import { rerankCandidatesCountSchema } from '@/components/rerank-candidates-count-item';
import { useModelValidIds } from '@/hooks/use-llm-request';
import { useEffect, useMemo } from 'react';
import { Control, UseFormTrigger, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';

// Match the Search App reader before MultiSelect receives its initial value.
export function normalizeSearchLanguages(stored: unknown): string[] {
  const values = Array.isArray(stored) ? stored : [stored];
  return values
    .filter((value): value is string => typeof value === 'string')
    .map((value) => value.trim())
    .filter(Boolean);
}

export const SearchSettingFormSchema = z
  .object({
    search_id: z.string().optional(),
    name: z.string().min(1, 'Name is required'),
    avatar: z.string().optional(),
    description: z.string().optional(),
    search_config: z.object({
      kb_ids: z.array(z.string()).min(1, 'At least one dataset is required'),
      keywords_similarity_weight: z.number().min(0).max(1),
      web_search: z.boolean(),
      similarity_threshold: z.number(),
      use_kg: z.boolean(),
      rerank_id: z.string(),
      use_rerank: z.boolean(),
      ...rerankCandidatesCountSchema,
      summary: z.boolean(),
      llm_setting: z.object({ ...LlmSettingFieldSchema, ...LLMIdFormField }),
      related_search: z.boolean(),
      query_mindmap: z.boolean(),
      doc_ids: z.array(z.string()),
      chat_id: z.string(),
      highlight: z.boolean(),
      keyword: z.boolean(),
      cross_languages: z.array(z.string()).default([]),
      ...MetadataFilterSchema,
    }),
    ...LlmSettingEnabledSchema,
  })
  .superRefine((data, ctx) => {
    if (data.search_config.use_rerank && !data.search_config.rerank_id) {
      ctx.addIssue({
        path: ['search_config', 'rerank_id'],
        message: 'Rerank model is required when rerank is enabled',
        code: z.ZodIssueCode.custom,
      });
    }

    const { summary, related_search, query_mindmap, llm_setting } =
      data.search_config;
    if ((summary || related_search || query_mindmap) && !llm_setting.llm_id) {
      ctx.addIssue({
        path: ['search_config', 'llm_setting', 'llm_id'],
        message:
          'Model is required when AI summary, related search, or query mindmap is enabled',
        code: z.ZodIssueCode.custom,
      });
    }
  });

export type SearchSettingFormData = z.infer<typeof SearchSettingFormSchema>;

const isModelValidationReady = (state: ReturnType<typeof useModelValidIds>) =>
  'isSettled' in state ? state.isSettled === true : state.isFetched;

/**
 * Extends the static schema with an existence check against the added-model
 * list: a persisted value may reference a model that has since been deleted.
 * Only validate selected models when their corresponding feature is enabled.
 */
export const useSearchSettingFormSchema = (
  resourceTenantId?: string,
  accessUserId?: string | null,
) => {
  const { t } = useTranslation();
  const rerankModelState = useModelValidIds(
    ModelTypeMap.rerank_id,
    resourceTenantId,
    accessUserId,
  );
  const llmModelState = useModelValidIds(
    ModelTypeMap.llm_id,
    resourceTenantId,
    accessUserId,
  );
  const { validIds: validRerankIds } = rerankModelState;
  const { validIds: validLlmIds } = llmModelState;
  const modelsFetched =
    isModelValidationReady(rerankModelState) &&
    isModelValidationReady(llmModelState);

  const formSchema = useMemo(
    () =>
      SearchSettingFormSchema.superRefine((formData, ctx) => {
        if (!modelsFetched) return;
        const {
          use_rerank,
          rerank_id,
          summary,
          related_search,
          query_mindmap,
          llm_setting,
        } = formData.search_config;
        if (use_rerank && rerank_id && !validRerankIds.has(rerank_id)) {
          ctx.addIssue({
            path: ['search_config', 'rerank_id'],
            message: t('common.modelUnavailable'),
            code: z.ZodIssueCode.custom,
          });
        }
        if (
          (summary || related_search || query_mindmap) &&
          llm_setting?.llm_id &&
          !validLlmIds.has(llm_setting.llm_id)
        ) {
          ctx.addIssue({
            path: ['search_config', 'llm_setting', 'llm_id'],
            message: t('common.modelUnavailable'),
            code: z.ZodIssueCode.custom,
          });
        }
      }),
    [modelsFetched, validRerankIds, validLlmIds, t],
  );

  return { formSchema, modelsFetched };
};

/**
 * A persisted model value never fires onChange validation, so once the
 * model list has loaded, revalidate explicitly — it may reference a model
 * that has since been deleted, and the error should be visible before
 * submit. Revalidate switch changes to clear errors when no LLM feature is enabled.
 *
 * Return the rerank switch state and LLM requirement for the form controls.
 */
export const useRevalidatePersistedModels = ({
  control,
  trigger,
  modelsFetched,
}: {
  control: Control<SearchSettingFormData>;
  trigger: UseFormTrigger<SearchSettingFormData>;
  modelsFetched: boolean;
}) => {
  const rerankModelEnabled = useWatch({
    control,
    name: 'search_config.use_rerank',
  });
  const [aiSummaryEnabled, relatedSearchEnabled, queryMindmapEnabled] =
    useWatch({
      control,
      name: [
        'search_config.summary',
        'search_config.related_search',
        'search_config.query_mindmap',
      ],
    });
  const llmRequired = !!(
    aiSummaryEnabled ||
    relatedSearchEnabled ||
    queryMindmapEnabled
  );
  const rerankId = useWatch({
    control,
    name: 'search_config.rerank_id',
  });
  const llmId = useWatch({
    control,
    name: 'search_config.llm_setting.llm_id',
  });

  useEffect(() => {
    if (!modelsFetched) return;
    if (rerankModelEnabled && rerankId) trigger('search_config.rerank_id');
    trigger('search_config.llm_setting.llm_id');
  }, [
    trigger,
    modelsFetched,
    rerankModelEnabled,
    llmRequired,
    rerankId,
    llmId,
  ]);

  return { rerankModelEnabled, llmRequired };
};

/*
 * Enterprise modifications - keep on sync from open-source ragflow.
 * - Wait for direct-model and model-group validation data to settle before
 *   validating persisted search model references. The selectors support
 *   enterprise model groups, so this readiness check cannot live in an overlay.
 *   Fall back to isFetched when syncing to open-source, where isSettled and
 *   model groups are unavailable.
 */
