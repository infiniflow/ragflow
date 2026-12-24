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

import { ModelTypeMap } from '@/components/model-tree-select';
import { useModelValidIds } from '@/hooks/use-llm-request';
import { IMemory } from '@/pages/memories/interface';
import { useEffect, useMemo } from 'react';
import {
  Control,
  UseFormClearErrors,
  UseFormTrigger,
  useWatch,
} from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import { useFetchMemoryMessageList } from '../memory-message/hook';
import { advancedSettingsFormSchema } from './advanced-settings-form';
import { basicInfoSchema } from './basic-form';
import { memoryModelFormSchema } from './memory-model-form';

/**
 * Extends the static schema with an existence check against the added-model
 * list: a persisted value may reference a model that has since been deleted.
 *
 * Model-group references resolve lazily — their availability depends on
 * tenant access plus the group list and members, which load after the model
 * list. Validating a group ref against `isFetched` alone would flag it
 * unavailable before those requests settle (a false positive that then sticks,
 * since a persisted value never re-fires onChange). So each field is checked
 * against its own state:
 *  - value present in validIds        -> valid, regardless of readiness;
 *  - value still resolving as a group -> show the pending message, do NOT
 *    conclude "unavailable" (getPendingMessage returns text only for an
 *    unsettled group ref, so it needs no ee-only isModelGroupRef import);
 *  - otherwise (direct model or settled group) -> unavailable.
 *
 * llm_id is checked in every state — a stale chat model breaks the memory's
 * chat flow, so the error surfaces (and blocks submit) even once messages
 * exist and the select has turned read-only. embd_id is checked only while
 * the memory is still empty: afterwards its select is read-only and the stale
 * value is tolerated, so the select's warning marker is the only signal there.
 */
export const useMemoryFormSchema = (
  tenantId?: string,
  ownerUserId?: string | null,
) => {
  const { t } = useTranslation();
  const { data: messageData } = useFetchMemoryMessageList();
  const modelsEditable = !messageData?.messages?.total_count;
  const {
    validIds: validLlmIds,
    isFetched: llmFetched,
    isSettled: llmSettled,
    getPendingMessage: getLlmPendingMessage,
  } = useModelValidIds(ModelTypeMap.llm_id, tenantId, ownerUserId);
  const {
    validIds: validEmbdIds,
    isFetched: embdFetched,
    isSettled: embdSettled,
    getPendingMessage: getEmbdPendingMessage,
  } = useModelValidIds(ModelTypeMap.embd_id, tenantId, ownerUserId);

  // Gate revalidation on readiness (group refs settled) rather than the model
  // list alone, mirroring the search-setting flow. `isSettled` is exposed by
  // both the ee hook and its stub, so it is always present here.
  const modelsFetched = llmSettled && embdSettled;

  const formSchema = useMemo(() => {
    const checkField = (
      ctx: z.RefinementCtx,
      value: string | undefined,
      path: 'llm_id' | 'embd_id',
      validIds: Set<string>,
      isFetched: boolean,
      getPendingMessage: (value?: string) => string | undefined,
    ) => {
      // Direct-model existence is unknown until the model list loads.
      if (!value || !isFetched || validIds.has(value)) return;
      ctx.addIssue({
        path: [path],
        // An unsettled group ref shows a "still resolving" message instead of
        // a premature "unavailable"; getPendingMessage returns text only for
        // such a ref, so no ee-only isModelGroupRef import is needed here.
        message: getPendingMessage(value) ?? t('common.modelUnavailable'),
        code: z.ZodIssueCode.custom,
      });
    };
    return z
      .object({
        id: z.string(),
        ...basicInfoSchema,
        ...memoryModelFormSchema(t),
        ...advancedSettingsFormSchema,
      })
      .superRefine((values, ctx) => {
        checkField(
          ctx,
          values.llm_id,
          'llm_id',
          validLlmIds,
          llmFetched,
          getLlmPendingMessage,
        );
        if (modelsEditable) {
          checkField(
            ctx,
            values.embd_id,
            'embd_id',
            validEmbdIds,
            embdFetched,
            getEmbdPendingMessage,
          );
        }
      });
  }, [
    t,
    modelsEditable,
    validLlmIds,
    llmFetched,
    getLlmPendingMessage,
    validEmbdIds,
    embdFetched,
    getEmbdPendingMessage,
  ]);

  return { formSchema, modelsFetched, modelsEditable };
};

/**
 * A persisted model value never fires onChange validation, so revalidate once
 * readiness has resolved — it may reference a model that has since been deleted
 * (or a model group whose availability is only known after the group list and
 * members load). The error is therefore visible before submit. llm_id
 * revalidates in every state; embd_id only while the memory is still empty
 * (read-only afterwards), where a stale error is dropped instead.
 */
export const useRevalidatePersistedModels = ({
  control,
  trigger,
  clearErrors,
  modelsFetched,
  modelsEditable,
}: {
  control: Control<IMemory>;
  trigger: UseFormTrigger<IMemory>;
  clearErrors: UseFormClearErrors<IMemory>;
  modelsFetched: boolean;
  modelsEditable: boolean;
}) => {
  const llmId = useWatch({ control, name: 'llm_id' });
  const embdId = useWatch({ control, name: 'embd_id' });

  useEffect(() => {
    if (!modelsFetched) return;
    if (llmId) trigger('llm_id');
    if (modelsEditable) {
      if (embdId) trigger('embd_id');
    } else {
      clearErrors('embd_id');
    }
  }, [trigger, clearErrors, modelsFetched, modelsEditable, llmId, embdId]);
};
