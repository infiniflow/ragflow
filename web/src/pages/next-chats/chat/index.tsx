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

import EmbedDialog from '@/components/embed-dialog';
import { useShowEmbedModal } from '@/components/embed-dialog/use-show-embed-dialog';
import { Button } from '@/components/ui/button';
import { SharedFrom } from '@/constants/chat';
import { ChatEvaluationButton } from '@/ee/pages/next-chats/chat/evaluation-button';
import { useSetModalState } from '@/hooks/common-hooks';
import {
  useFetchChat,
  useFetchSessionManually,
  useGetChatSearchParams,
} from '@/hooks/use-chat-request';
import { IClientConversation } from '@/interfaces/database/chat';
import { RootLayoutContainer } from '@/layouts/root-layout';
import { isEmpty } from 'lodash';
import { LucideSend } from 'lucide-react';
import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router';
import { useHandleClickConversationCard } from '../hooks/use-click-card';
import { ChatSettings } from './app-settings/chat-settings';
import { MultipleChatBox } from './chat-box/next-multiple-chat-box';
import { SingleChatBox } from './chat-box/single-chat-box';
import { ChatSidebar } from './sidebar';
import { useAddChatBox } from './use-add-box';
import { useSwitchDebugMode } from './use-switch-debug-mode';

export default function Chat() {
  const { t } = useTranslation();
  const [currentConversation, setCurrentConversation] =
    useState<IClientConversation>({} as IClientConversation);

  const { fetchSessionManually } = useFetchSessionManually();

  const { handleConversationCardClick, controller, stopOutputMessage } =
    useHandleClickConversationCard();

  const { isDebugMode, enterDebugMode, exitDebugMode } = useSwitchDebugMode();
  const { removeChatBox, addChatBox, chatBoxIds } = useAddChatBox(isDebugMode);
  const {
    visible: settingsVisible,
    showModal: showSettings,
    hideModal: hideSettings,
  } = useSetModalState();

  const { conversationId, isNew } = useGetChatSearchParams();
  const { data: chatInfo } = useFetchChat();
  const { id } = useParams();
  const { showEmbedModal, hideEmbedModal, embedVisible, beta } =
    useShowEmbedModal();

  const handleOpenSettings = useCallback(() => {
    exitDebugMode();
    showSettings();
  }, [exitDebugMode, showSettings]);

  const handleOpenMultipleModels = useCallback(() => {
    hideSettings();
    enterDebugMode();
  }, [enterDebugMode, hideSettings]);

  const handleShowSingleChat = useCallback(() => {
    hideSettings();
    exitDebugMode();
  }, [exitDebugMode, hideSettings]);

  // The URL is the single source of truth for which conversation is open:
  // card clicks, "+" and the temp→real id swap after the first send all land
  // here. Clear first so the previous conversation's messages and references
  // can never leak into the newly opened one while the fetch is in flight.
  useEffect(() => {
    setCurrentConversation((previous) =>
      isEmpty(previous) ? previous : ({} as IClientConversation),
    );
    if (!conversationId || isNew === 'true') return;

    let cancelled = false;
    fetchSessionManually(conversationId).then((conversation) => {
      if (!cancelled && !isEmpty(conversation)) {
        setCurrentConversation(conversation);
      }
    });
    return () => {
      cancelled = true;
    };
  }, [conversationId, isNew, fetchSessionManually]);

  const conversationTitle = currentConversation?.name;
  const headerTitle = conversationTitle || t('chat.newConversation');
  const headerMeta = conversationTitle ? (chatInfo?.name ?? '') : '';

  return (
    <RootLayoutContainer>
      <section
        className="h-full flex flex-col bg-bg-base"
        data-testid="chat-detail"
      >
        <article className="flex flex-1 min-h-0">
          <ChatSidebar
            handleConversationCardClick={handleConversationCardClick}
            settingsActive={settingsVisible}
            multipleModelsActive={isDebugMode}
            onOpenSettings={handleOpenSettings}
            onOpenMultipleModels={handleOpenMultipleModels}
            onShowSingleChat={handleShowSingleChat}
          ></ChatSidebar>

          <section className="flex min-h-0 min-w-0 flex-1 flex-col">
            {!settingsVisible && (
              <header className="flex h-11 shrink-0 items-center justify-between gap-3 border-b border-border-button px-6">
                <div className="min-w-0">
                  <h2 className="truncate text-[12.5px] font-semibold text-text-primary">
                    {headerTitle}
                  </h2>
                  {headerMeta && (
                    <p className="truncate text-[10.5px] text-text-disabled">
                      {headerMeta}
                    </p>
                  )}
                </div>
                <div className="flex shrink-0 items-center gap-1">
                  <ChatEvaluationButton />
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={showEmbedModal}
                    data-testid="chat-detail-embed-open"
                  >
                    <LucideSend className="size-3.5" />
                    {t('common.embedIntoSite')}
                  </Button>
                </div>
              </header>
            )}

            <div
              className="flex min-h-0 min-w-0 flex-1 flex-col"
              data-testid="chat-detail-content-frame"
            >
              {isDebugMode ? (
                <section
                  className="h-full flex flex-col"
                  data-testid="chat-detail-multimodel-root"
                >
                  <header className="px-6 pt-4 pb-3">
                    <span className="text-[15px] font-semibold text-text-primary">
                      {t('chat.multipleModels')} ({chatBoxIds.length}/3)
                    </span>
                  </header>

                  <MultipleChatBox
                    chatBoxIds={chatBoxIds}
                    controller={controller}
                    removeChatBox={removeChatBox}
                    addChatBox={addChatBox}
                    stopOutputMessage={stopOutputMessage}
                    conversation={currentConversation}
                  ></MultipleChatBox>
                </section>
              ) : settingsVisible ? (
                <ChatSettings />
              ) : (
                <SingleChatBox conversation={currentConversation} />
              )}
            </div>
          </section>
        </article>

        <EmbedDialog
          visible={embedVisible}
          hideModal={hideEmbedModal}
          token={id!}
          from={SharedFrom.Chat}
          beta={beta}
          isAgent={false}
        />
      </section>
    </RootLayoutContainer>
  );
}
