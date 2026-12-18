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

import { useSetModalState } from '@/hooks/common-hooks';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import { useCreateChat } from '@/hooks/use-chat-request';
import { useFetchDefaultModelDictionary } from '@/hooks/use-llm-request';
import { useCallback, useMemo } from 'react';
import { useTranslation } from 'react-i18next';

export const useCreateChatDialog = () => {
  const {
    visible: createChatVisible,
    hideModal: hideCreateChatModal,
    showModal: showCreateChatModal,
  } = useSetModalState();
  const { createChat, loading: createLoading } = useCreateChat();
  const { navigateToChat } = useNavigatePage();
  const { t } = useTranslation();
  const defaultModelDictionary =
    useFetchDefaultModelDictionary(createChatVisible);
  const defaultLlmId = defaultModelDictionary?.llm_id ?? '';

  const InitialData = useMemo(
    () => ({
      name: '',
      icon: '',
      language: 'English',
      description: '',
      dataset_ids: [],
      prompt_config: {
        empty_response: '',
        prologue: t('chat.setAnOpenerInitial'),
        quote: true,
        keyword: false,
        tts: false,
        system: t('chat.systemInitialValue'),
        refine_multiturn: false,
        use_kg: false,
        reasoning: false,
        parameters: [
          { key: 'knowledge', optional: false },
          { key: 'date', optional: true },
        ],
      },
      llm_id: defaultLlmId,
      tenant_llm_id: defaultLlmId,
      llm_setting: {},
      similarity_threshold: 0.2,
      keywords_similarity_weight: 0.7,
      top_n: 8,
      rerank_candidates_count: 64,
    }),
    [t, defaultLlmId],
  );

  const onCreateChatOk = useCallback(
    async (name: string) => {
      const createdChat = await createChat({ ...InitialData, name });
      if (createdChat) {
        hideCreateChatModal();
        navigateToChat(createdChat.id)();
      }
    },
    [InitialData, createChat, hideCreateChatModal, navigateToChat],
  );

  return {
    createChatLoading: createLoading,
    onCreateChatOk,
    createChatVisible,
    hideCreateChatModal,
    showCreateChatModal,
  };
};
