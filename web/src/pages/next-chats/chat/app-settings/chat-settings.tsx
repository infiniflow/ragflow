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

import { SettingsFormLayout } from '@/components/settings-form-layout';
import { Form } from '@/components/ui/form';
import {
  ModelResourceAccessUserIdContext,
  ModelResourceTenantIdContext,
} from '@/hooks/use-llm-request';
import { DatasetMetadata } from '@/constants/chat';
import {
  AgenticRagKeys,
  useFetchChat,
  useUpdateChat,
} from '@/hooks/use-chat-request';
import { useFetchUserInfo } from '@/hooks/use-user-setting-request';
import {
  useFetchDefaultModelDictionary,
  useFindLlmByUuid,
} from '@/hooks/use-llm-request';
import { useChatSessionAccess } from '@/ee/pages/next-chats/chat-session-access';
import {
  useRevalidateStaleDatasetIds,
  useStaleDatasetFormSchema,
} from '@/hooks/use-stale-dataset-validation';
import { IAgenticRagSettings } from '@/interfaces/database/chat';
import {
  deriveModelPreset,
  removeUselessFieldsFromValues,
  setLLMSettingEnabledValues,
} from '@/utils/form';
import { zodResolver } from '@hookform/resolvers/zod';
import { useQueryClient } from '@tanstack/react-query';
import { isEmpty, omit } from 'lodash';
import { useEffect } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router';
import { z } from 'zod';
import ChatBasicSetting from './chat-basic-settings';
import { ChatPromptEngine } from './chat-prompt-engine';
import { resolveAgenticRagSubmitValue } from './agentic-rag-submit';
import {
  resolveDecisionModelFormValue,
  resolveDecisionModelSubmitValue,
} from './decision-model-value';
import { SavingButton } from './saving-button';
import { useChatSettingSchema } from './use-chat-setting-schema';
import { useRevealSubmitErrors } from './use-reveal-submit-errors';
import { getWebSearchProvider } from '../web-search-api-key';

export function ChatSettings() {
  const { t } = useTranslation();
  const { data, loading: chatLoading } = useFetchChat();
  const { data: userInfo } = useFetchUserInfo();
  const { canManageAll: canEditSettings } = useChatSessionAccess(
    data,
    userInfo?.id,
  );

  const chatSettingSchema = useChatSettingSchema();
  const { formSchema, datasetsFetched } = useStaleDatasetFormSchema(
    chatSettingSchema,
    data?.dataset_ids,
    { accessUserId: data?.user_id },
  );
  const { updateChat, loading } = useUpdateChat();
  const findLlmByUuid = useFindLlmByUuid(
    data?.tenant_id,
    chatLoading ? null : (data?.user_id ?? null),
  );
  const defaultModelDictionary = useFetchDefaultModelDictionary();
  const defaultDecisionId = defaultModelDictionary.decision_id ?? '';
  const queryClient = useQueryClient();
  const { id } = useParams();

  const {
    formContainerRef,
    handleInvalidSubmit,
    modelSettingOpen,
    onModelSettingOpenChange,
    advancedSettingOpen,
    onAdvancedSettingOpenChange,
    naiveSettingOpen,
    onNaiveSettingOpenChange,
    agenticSettingOpen,
    onAgenticSettingOpenChange,
  } = useRevealSubmitErrors();

  type FormSchemaType = z.infer<typeof formSchema>;

  const form = useForm<FormSchemaType>({
    resolver: zodResolver(formSchema),
    // shouldUnregister: false keeps every field mounted in the form state, which
    // includes all per-provider *_api_key fields. Switching provider therefore
    // KEEPS the keys already typed for the others and saves them with the dialog —
    // deliberate (a user may switch back), but it is why the payload can carry more
    // than one provider key.
    shouldUnregister: false,
    disabled: !canEditSettings,
    mode: 'onChange',
    defaultValues: {
      name: '',
      icon: '',
      description: '',
      dataset_ids: [],
      prompt_config: {
        quote: true,
        keyword: false,
        tts: false,
        refine_multiturn: true,
        system: '',
        parameters: [],
        reasoning: false,
        cross_languages: [],
      },
      top_n: 8,
      rerank_candidates_count: 64,
      similarity_threshold: 0.2,
      keywords_similarity_weight: 0.8,
      meta_data_filter: {
        method: DatasetMetadata.Disabled,
        manual: [],
      },
    },
  });

  async function onSubmit(values: FormSchemaType) {
    if (!canEditSettings) return;

    const nextValues: Record<string, any> = removeUselessFieldsFromValues(
      values,
      'llm_setting.',
    );

    // Add model_type to llm_setting based on the selected llm_id
    if (nextValues.llm_id) {
      nextValues.llm_setting = {
        ...nextValues.llm_setting,
        model_type: findLlmByUuid(nextValues.llm_id)?.model_type || 'chat',
      };
    }

    // Keep the override in sync with the shipped default on every save while
    // preserving a custom content or complete tools override.
    const agenticRag = resolveAgenticRagSubmitValue(
      values.prompt_config?.agentic_rag,
      queryClient.getQueryData<IAgenticRagSettings>(AgenticRagKeys.config(id))
        ?.defaults?.content,
    );

    nextValues.prompt_config = {
      ...nextValues.prompt_config,
      agentic_rag: agenticRag,
    };

    // The decision TreeSelect clears to '', but the backend reads only a
    // missing key / null as "inherit the tenant default" and would treat ''
    // as a literal empty model id. Normalise at the point where form values
    // become the wire payload, so clearing the override really persists.
    // A chat that never had an override also shows the tenant default; mapping
    // that display value back to null keeps it inheriting future default changes.
    nextValues.decision_id = resolveDecisionModelSubmitValue(
      nextValues.decision_id,
      defaultDecisionId,
      data?.decision_id,
    );

    updateChat({
      chatId: id!,
      params: {
        ...omit(data, [
          'operator_permission',
          'tenant_id',
          'user_id',
          'tenant_llm_id',
          'tenant_rerank_id',
          'tenant_decision_id',
          'created_by',
          'create_time',
          'create_date',
          'update_time',
          'update_date',
          'id',
          'top_k',
        ]),
        ...nextValues,
      },
    });
  }

  useEffect(() => {
    const llmSettingEnabledValues = setLLMSettingEnabledValues(
      data.llm_setting,
    );

    const keywordsSimilarityWeight = data.keywords_similarity_weight ?? 0.7;
    const nextData = {
      ...omit(data, ['top_k']),
      prompt_config: {
        ...data.prompt_config,
        // reset() skips undefined values, so fall back to '' to clear the field
        web_search_provider: getWebSearchProvider(data.prompt_config) ?? '',
      },
      llm_setting: {
        ...data.llm_setting,
        // The preset name is never persisted (removeUselessFieldsFromValues
        // strips it on save); derive it from the stored sampling values.
        parameter: deriveModelPreset(data.llm_setting),
      },
      ...llmSettingEnabledValues,
      keywords_similarity_weight: keywordsSimilarityWeight,
      decision_id: resolveDecisionModelFormValue(
        data.decision_id,
        defaultDecisionId,
      ),
    };

    if (!isEmpty(data)) {
      form.reset(nextData as FormSchemaType);
    }
  }, [data, form, defaultDecisionId]);

  useRevalidateStaleDatasetIds(form, datasetsFetched);

  return (
    <ModelResourceTenantIdContext.Provider value={data?.tenant_id}>
      <ModelResourceAccessUserIdContext.Provider
        value={chatLoading ? null : (data?.user_id ?? null)}
      >
        <Form {...form}>
          <form
            ref={formContainerRef}
            onSubmit={form.handleSubmit(onSubmit, handleInvalidSubmit)}
            className="flex min-h-0 flex-1 flex-col"
          >
            <SettingsFormLayout
              data-testid="chat-detail-settings"
              header={
                <h2 className="mb-10 text-2xl font-medium text-text-primary">
                  {t('common.configuration')}
                </h2>
              }
              actions={
                canEditSettings ? (
                  <SavingButton loading={loading}></SavingButton>
                ) : undefined
              }
            >
              <section className="space-y-6">
                <ChatBasicSetting
                  collapseOpen={modelSettingOpen}
                  onCollapseOpenChange={onModelSettingOpenChange}
                  accessUserId={data?.user_id}
                ></ChatBasicSetting>
                <ChatPromptEngine
                  advancedSettingOpen={advancedSettingOpen}
                  onAdvancedSettingOpenChange={onAdvancedSettingOpenChange}
                  naiveSettingOpen={naiveSettingOpen}
                  onNaiveSettingOpenChange={onNaiveSettingOpenChange}
                  agenticSettingOpen={agenticSettingOpen}
                  onAgenticSettingOpenChange={onAgenticSettingOpenChange}
                ></ChatPromptEngine>
              </section>
            </SettingsFormLayout>
          </form>
        </Form>
      </ModelResourceAccessUserIdContext.Provider>
    </ModelResourceTenantIdContext.Provider>
  );
}
