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
import { TruncatedText } from '@/components/truncated-text';
import { Button } from '@/components/ui/button';
import { CardContent } from '@/components/ui/card';
import { ResizablePanel, ResizablePanelGroup } from '@/components/ui/resizable';
import { SharedFrom } from '@/constants/chat';
import { ChatEvaluationButton } from '@/ee/pages/next-chats/chat/evaluation-button';
import { useSetModalState } from '@/hooks/common-hooks';
import {
  useFetchSessionManually,
  useGetChatSearchParams,
} from '@/hooks/use-chat-request';
import {
  IClientConversation,
  IReferenceChunk,
} from '@/interfaces/database/chat';
import { RootLayoutContainer } from '@/layouts/root-layout';
import { useSize } from 'ahooks';
import clamp from 'lodash/clamp';
import isEmpty from 'lodash/isEmpty';
import { LucideSend } from 'lucide-react';
import { AnimatePresence } from 'motion/react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router';
import { useHandleClickConversationCard } from '../hooks/use-click-card';
import { ChatSettings } from './app-settings/chat-settings';
import { MultipleChatBox } from './chat-box/next-multiple-chat-box';
import { SingleChatBox } from './chat-box/single-chat-box';
import { ResizableReferencePanel, type ChatReference } from './reference-panel';
import { ChatSidebar } from './sidebar';
import { useAddChatBox } from './use-add-box';
import { useSwitchDebugMode } from './use-switch-debug-mode';

// Right panel share of (message list + reference panel), in percent: 1/3..2/3.
const ReferencePanelMinSize = 100 / 3;
const ReferencePanelMaxSize = 200 / 3;
const ReferencePanelDefaultSize = ReferencePanelMinSize;
const ReferencePanelMinPixelWidth = 400;

function getRightPanelSizeBounds(width?: number) {
  const minPixelPercent = width
    ? (ReferencePanelMinPixelWidth / width) * 100
    : ReferencePanelMinSize;
  const minSize = clamp(minPixelPercent, ReferencePanelMinSize, 50);
  const maxSize = Math.max(
    minSize,
    clamp(100 - minPixelPercent, ReferencePanelMinSize, ReferencePanelMaxSize),
  );
  return {
    defaultSize: clamp(ReferencePanelDefaultSize, minSize, maxSize),
    minSize,
    maxSize,
  };
}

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
  const [activeReference, setActiveReference] = useState<ChatReference | null>(
    null,
  );
  const openReference = useCallback(
    (documentId: string, chunk: IReferenceChunk) => {
      setActiveReference({ documentId, chunk });
    },
    [],
  );
  const closeReference = useCallback(() => {
    setActiveReference(null);
  }, []);

  const { conversationId, isNew } = useGetChatSearchParams();
  const { id } = useParams();
  const { showEmbedModal, hideEmbedModal, embedVisible, beta } =
    useShowEmbedModal();

  const handleOpenSettings = useCallback(() => {
    exitDebugMode();
    closeReference();
    showSettings();
  }, [exitDebugMode, closeReference, showSettings]);

  const handleOpenMultipleModels = useCallback(() => {
    hideSettings();
    closeReference();
    enterDebugMode();
  }, [enterDebugMode, hideSettings, closeReference]);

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

  const [referenceOwnerKey, setReferenceOwnerKey] = useState(
    `${id}/${conversationId}`,
  );
  const currentChatKey = `${id}/${conversationId}`;
  if (referenceOwnerKey !== currentChatKey) {
    setReferenceOwnerKey(currentChatKey);
    setActiveReference(null);
  }

  const showReferencePanel =
    activeReference !== null && !settingsVisible && !isDebugMode;

  const splitWrapperRef = useRef<HTMLDivElement | null>(null);
  const { defaultSize, minSize, maxSize } = getRightPanelSizeBounds(
    useSize(splitWrapperRef)?.width,
  );

  const chatContent = (
    <div
      className="flex h-full min-h-0 min-w-0 flex-1 flex-col"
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
          <SingleChatBox
            conversation={currentConversation}
            onOpenReference={openReference}
          />
        </CardContent>
      )}
    </div>
  );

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
                <header className="flex h-[60px] shrink-0 items-center justify-between gap-4 border-b-0.5 border-border-button px-10">
                  <div className="flex min-w-0 flex-1 items-center">
                    {currentConversation.name && (
                      <TruncatedText
                        as="h2"
                        className="min-w-0 flex-1 truncate text-base font-medium text-text-primary"
                        tooltip={currentConversation.name}
                      >
                        {currentConversation.name}
                      </TruncatedText>
                    )}
                  </div>
                  <div className="flex shrink-0 items-center gap-2">
                    <ChatEvaluationButton />
                    <Button
                      variant="ghost"
                      onClick={showEmbedModal}
                      data-testid="chat-detail-embed-open"
                    >
                      <LucideSend />
                      {t('common.embedIntoSite')}
                    </Button>
                  </div>
                </header>
              )}

              <div
                ref={splitWrapperRef}
                className="flex min-h-0 min-w-0 flex-1 overflow-hidden"
              >
                <ResizablePanelGroup
                  direction="horizontal"
                  className="min-h-0 min-w-0 flex-1 overflow-hidden"
                >
                  <ResizablePanel className="min-h-0 min-w-0 overflow-hidden">
                    {chatContent}
                  </ResizablePanel>
                  <AnimatePresence initial={false}>
                    {showReferencePanel && activeReference ? (
                      <ResizableReferencePanel
                        key="reference-panel"
                        reference={activeReference}
                        defaultSize={defaultSize}
                        minSize={minSize}
                        maxSize={maxSize}
                        containerRef={splitWrapperRef}
                        onClose={closeReference}
                      />
                    ) : null}
                  </AnimatePresence>
                </ResizablePanelGroup>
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
