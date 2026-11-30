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
 * llm_id is checked in every state — a stale chat model breaks the memory's
 * chat flow, so the error surfaces (and blocks submit) even once messages
 * exist and the select has turned read-only. embd_id is checked only while
 * the memory is still empty: afterwards its select is read-only and the
 * stale value is tolerated, so the select's warning marker is the only
 * signal there.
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
    isFetched: llmModelsFetched,
    isSettled: llmModelsSettled,
    getPendingMessage: llmPendingMessage,
  } = useModelValidIds(ModelTypeMap.llm_id, tenantId, ownerUserId);
  const {
    validIds: validEmbdIds,
    isFetched: embdModelsFetched,
    isSettled: embdModelsSettled,
    getPendingMessage: embdPendingMessage,
  } = useModelValidIds(ModelTypeMap.embd_id, tenantId, ownerUserId);
  // A group reference resolves asynchronously, so the list can be fetched while
  // one of its ids is still outstanding. "Loaded" therefore means settled, not
  // merely fetched: revalidating before that would flag a reference that is
  // still on its way.
  const modelsFetched =
    llmModelsFetched &&
    embdModelsFetched &&
    llmModelsSettled &&
    embdModelsSettled;

  const formSchema = useMemo(
    () =>
      z
        .object({
          id: z.string(),
          ...basicInfoSchema,
          ...memoryModelFormSchema(t),
          ...advancedSettingsFormSchema,
        })
        .superRefine((values, ctx) => {
          if (!llmModelsFetched || !embdModelsFetched) return;
          // An id that is not in validIds is either gone or still resolving. The
          // pending message is what the select shows for the same value, so the
          // error and the marker agree instead of one calling it unavailable.
          const report = (
            path: 'llm_id' | 'embd_id',
            value: string,
            validIds: Set<string>,
            pendingMessage?: (id: string) => string | undefined,
          ) => {
            if (!value || validIds.has(value)) return;
            ctx.addIssue({
              path: [path],
              message: pendingMessage?.(value) ?? t('common.modelUnavailable'),
              code: z.ZodIssueCode.custom,
            });
          };
          report('llm_id', values.llm_id, validLlmIds, llmPendingMessage);
          if (modelsEditable) {
            report('embd_id', values.embd_id, validEmbdIds, embdPendingMessage);
          }
        }),
    [
      t,
      llmModelsFetched,
      embdModelsFetched,
      modelsEditable,
      validLlmIds,
      validEmbdIds,
      llmPendingMessage,
      embdPendingMessage,
    ],
  );

  return { formSchema, modelsFetched, modelsEditable };
};

/**
 * A persisted model value never fires onChange validation, so revalidate
 * once the model list has loaded — it may reference a since-deleted model,
 * and the error should be visible before submit. llm_id revalidates in
 * every state; embd_id only while the memory is still empty (read-only
 * afterwards), where a stale error is dropped instead.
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
