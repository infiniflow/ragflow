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

import {
  ResizableReferencePanel,
  type ChatReference,
} from '@/components/chat-reference-panel';
import { getReferencePanelSizeBounds } from '@/components/chat-reference-panel/utils';
import { EmbedContainer } from '@/components/embed-container';
import { NextMessageInput } from '@/components/message-input/next';
import MessageItem from '@/components/message-item';
import { ResizablePanel, ResizablePanelGroup } from '@/components/ui/resizable';
import { useSyncThemeFromParams } from '@/components/theme-provider';
import { VirtualMessageList } from '@/components/virtual-message-list';
import { MessageType } from '@/constants/chat';
import { useFetchExternalChatInfo } from '@/hooks/use-chat-request';
import type { IReferenceChunk } from '@/interfaces/database/chat';
import i18n, { changeLanguageAsync } from '@/locales/config';
import { useSize } from 'ahooks';
import { AnimatePresence } from 'motion/react';
import React, { forwardRef, useCallback, useRef, useState } from 'react';
import { useSendButtonDisabled } from '../hooks/use-button-disabled';
import {
  useGetSharedChatSearchParams,
  useSendSharedMessage,
} from '../hooks/use-send-shared-message';
import { useMessageReferences } from '../hooks/use-message-references';
import { EmptyReference } from '../utils';

const ChatContainer = () => {
  const {
    sharedId: conversationId,
    locale,
    theme,
    visibleAvatar,
  } = useGetSharedChatSearchParams();
  useSyncThemeFromParams(theme);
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

  const {
    handlePressEnter,
    draft,
    handleInputChange,
    value,
    sendLoading,
    derivedMessages,
    hasError,
    stopOutputMessage,
    virtualizer,
    messageContainerRef,
    removeAllMessagesExceptFirst,
  } = useSendSharedMessage();
  const sendDisabled = useSendButtonDisabled(value);
  const { data: chatInfo } = useFetchExternalChatInfo();

  const messageReferences = useMessageReferences(derivedMessages);

  const handleReset = useCallback(() => {
    closeReference();
    removeAllMessagesExceptFirst();
  }, [closeReference, removeAllMessagesExceptFirst]);

  const splitWrapperRef = useRef<HTMLDivElement | null>(null);
  const { defaultSize, minSize, maxSize } = getReferencePanelSizeBounds(
    useSize(splitWrapperRef)?.width,
  );

  React.useEffect(() => {
    if (locale && i18n.language !== locale) {
      changeLanguageAsync(locale, { persist: false });
    }
  }, [locale, visibleAvatar]);

  const avatarDialogSrc = chatInfo.avatar;

  if (!conversationId) {
    return <div>empty</div>;
  }

  return (
    <EmbedContainer
      title={chatInfo.title}
      avatar={chatInfo.avatar}
      handleReset={handleReset}
      hideReset={sendLoading}
    >
      <div
        ref={splitWrapperRef}
        className="flex h-[90vh] min-h-0 min-w-0 overflow-hidden"
      >
        <ResizablePanelGroup
          direction="horizontal"
          className="min-h-0 min-w-0 flex-1 overflow-hidden"
        >
          <ResizablePanel className="min-h-0 min-w-0 overflow-hidden">
            <div className="flex h-full min-h-0 min-w-0 flex-col">
              <div
                ref={messageContainerRef}
                className="min-h-0 flex-1 overflow-x-hidden overflow-y-auto px-5 pt-4 pb-8 scrollbar-auto"
              >
                <VirtualMessageList
                  className="mx-auto w-full max-w-[clamp(780px,60%,1120px)]"
                  items={derivedMessages}
                  virtualizer={virtualizer}
                  renderItem={(message, i) => (
                    <MessageItem
                      visibleAvatar={visibleAvatar}
                      avatarDialog={avatarDialogSrc}
                      item={message}
                      nickname="You"
                      reference={
                        messageReferences.get(message) ?? EmptyReference
                      }
                      loading={
                        message.role === MessageType.Assistant &&
                        sendLoading &&
                        derivedMessages.length - 1 === i
                      }
                      index={i}
                      isLast={derivedMessages.length - 1 === i}
                      sendLoading={sendLoading}
                      clickDocumentButton={openReference}
                      showLikeButton={false}
                      showLoudspeaker={false}
                    />
                  )}
                />
              </div>
              <div className="shrink-0 px-5 pt-2 pb-5">
                <div className="mx-auto w-full max-w-[clamp(780px,60%,1120px)]">
                  <NextMessageInput
                    isShared
                    {...draft}
                    value={value}
                    disabled={hasError}
                    sendDisabled={sendDisabled}
                    resize="vertical"
                    conversationId={conversationId}
                    onInputChange={handleInputChange}
                    onPressEnter={handlePressEnter}
                    sendLoading={sendLoading}
                    uploadMethod="external_upload_and_parse"
                    showUploadIcon={false}
                    stopOutputMessage={stopOutputMessage}
                    showReasoning
                    showInternet={
                      chatInfo?.has_web_search_provider ??
                      chatInfo?.has_tavily_key
                    }
                  ></NextMessageInput>
                </div>
              </div>
            </div>
          </ResizablePanel>
          <AnimatePresence initial={false}>
            {activeReference ? (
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
    </EmbedContainer>
  );
};

export default forwardRef(ChatContainer);
