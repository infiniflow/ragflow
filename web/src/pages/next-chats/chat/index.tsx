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
import { PageFrame } from '@/components/page-frame';
import { Button } from '@/components/ui/button';
import { CardContent } from '@/components/ui/card';
import { SharedFrom } from '@/constants/chat';
import { ChatEvaluationButton } from '@/ee/pages/next-chats/chat/evaluation-button';
import { useSetModalState } from '@/hooks/common-hooks';
import {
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

  return (
    <RootLayoutContainer>
      <section className="h-full flex flex-col" data-testid="chat-detail">
        <article className="flex flex-1 min-h-0">
          <ChatSidebar
            handleConversationCardClick={handleConversationCardClick}
            settingsActive={settingsVisible}
            multipleModelsActive={isDebugMode}
            onOpenSettings={handleOpenSettings}
            onOpenMultipleModels={handleOpenMultipleModels}
            onShowSingleChat={handleShowSingleChat}
          ></ChatSidebar>

          <section className="min-h-0 min-w-0 flex-1 pt-2.5">
            <PageFrame>
              {!settingsVisible && (
                <header className="flex shrink-0 justify-end p-5">
                  <ChatEvaluationButton />
                  <Button
                    variant="ghost"
                    onClick={showEmbedModal}
                    data-testid="chat-detail-embed-open"
                  >
                    <LucideSend />
                    {t('common.embedIntoSite')}
                  </Button>
                </header>
              )}

              <div
                className="flex min-h-0 min-w-0 flex-1 flex-col"
                data-testid="chat-detail-content-frame"
              >
                {isDebugMode ? (
                  <section
                    className="pt-5 pb-14 h-full flex flex-col"
                    data-testid="chat-detail-multimodel-root"
                  >
                    <header className="px-10 pb-5">
                      <span className="text-2xl">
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
                  <CardContent className="flex-1 p-0 min-h-0">
                    <SingleChatBox conversation={currentConversation} />
                  </CardContent>
                )}
              </div>
            </PageFrame>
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
