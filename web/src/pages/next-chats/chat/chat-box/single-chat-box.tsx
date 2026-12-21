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

import { NextMessageInput } from '@/components/message-input/next';
import { useChatSessionAccess } from '@/ee/pages/next-chats/chat-session-access';
import MessageItem from '@/components/message-item';
import PdfSheet from '@/components/pdf-drawer';
import { useClickDrawer } from '@/components/pdf-drawer/hooks';
import { VirtualMessageList } from '@/components/virtual-message-list';
import { ChatSessionSource, MessageType } from '@/constants/chat';
import { useFetchChat, useGetChatSearchParams } from '@/hooks/use-chat-request';
import { useFetchUserInfo } from '@/hooks/use-user-setting-request';
import { IClientConversation } from '@/interfaces/database/chat';
import { memo, useEffect, type ComponentProps } from 'react';
import {
  useGetSendButtonDisabled,
  useSendButtonDisabled,
} from '../../hooks/use-button-disabled';
import { useCreateConversationBeforeUploadDocument } from '../../hooks/use-create-conversation';
import { useSendMessage } from '../../hooks/use-send-chat-message';
import { useMessageReferences } from '../../hooks/use-message-references';
import { EmptyReference } from '../../utils';
import { useShowInternet } from '../use-show-internet';
import { ChatTurnView } from '../../chat-stream/turn-view';
import { ChatQueue } from '../../chat-stream/queue';
import { useChatStreamStore } from '../../chat-stream/store';
import { mergeLocalMessageState } from '../../chat-stream/utils';
import {
  fetchSessionHistory,
  fetchTurn,
} from '@/services/chat-completion-stream';
import { buildMessageListWithUuid } from '@/utils/chat';

interface IProps {
  conversation: IClientConversation;
}

type ChatMessageRowProps = Omit<
  ComponentProps<typeof MessageItem>,
  'processView'
> &
  Pick<
    ComponentProps<typeof ChatTurnView>,
    'chatId' | 'sessionId' | 'userId' | 'canSend'
  > & {
    showProcess: boolean;
  };

const ChatMessageRow = memo(function ChatMessageRow({
  showProcess,
  chatId,
  sessionId,
  userId,
  canSend,
  ...message
}: ChatMessageRowProps) {
  return (
    <MessageItem
      {...message}
      processView={
        showProcess ? (
          <ChatTurnView
            key={[userId, sessionId, message.item.turn_id, canSend].join('/')}
            item={message.item}
            chatId={chatId}
            sessionId={sessionId}
            userId={userId}
            reference={message.reference}
            clickDocumentButton={message.clickDocumentButton}
            canSend={canSend}
          />
        ) : undefined
      }
    />
  );
});

export function SingleChatBox({ conversation }: IProps) {
  const { data: userInfo } = useFetchUserInfo();
  const {
    value,
    virtualizer,
    messageContainerRef,
    sendLoading,
    restoring,
    messages,
    isUploading,
    handleInputChange,
    handlePressEnter,
    regenerateMessage,
    removeMessageById,
    handleUploadFile,
    removeFile,
    hydrateFromServer,
    stopOutputMessage,
    sendQueuedMessage,
  } = useSendMessage(userInfo.id, conversation.active_turn_id);
  const { data: currentDialog } = useFetchChat();
  const { conversationId, isNew } = useGetChatSearchParams();
  const hasQueue = useChatStreamStore(
    (state) => !!state.sessions[conversationId]?.queue?.length,
  );
  const queueReady =
    !!currentDialog.tenant_id && !!currentDialog.config_version;
  const sessionAccess = useChatSessionAccess(
    currentDialog,
    userInfo.id,
    conversation.user_id,
    !conversationId || isNew === 'true' || conversation.is_new,
  );
  const { createConversationBeforeUploadDocument } =
    useCreateConversationBeforeUploadDocument();
  const disabled = useGetSendButtonDisabled();
  const sendDisabled = useSendButtonDisabled(value);
  const isReadOnlyConversation =
    conversation.source === ChatSessionSource.EmbedWeb ||
    conversation.source === ChatSessionSource.ChatChannel;
  const { visible, hideModal, documentId, selectedChunk, clickDocumentButton } =
    useClickDrawer();

  const showInternet = useShowInternet();

  const messageReferences = useMessageReferences(messages);
  const canSend =
    !!userInfo.id &&
    !disabled &&
    !isReadOnlyConversation &&
    sessionAccess.canSend;

  useEffect(() => {
    const state = useChatStreamStore.getState();
    if (!userInfo.id) return;
    const stale = Object.entries(state.sessions)
      .filter(([, entry]) => entry.ownerId && entry.ownerId !== userInfo.id)
      .map(([id]) => id);
    if (stale.length) state.removeSessions(stale);
    if (conversation.id !== conversationId) return;
    if (!canSend) {
      state.patchSession(conversationId, {
        queue: [],
        paused: true,
        expanded: {},
      });
      return;
    }
    state.patchSession(conversationId, { ownerId: userInfo.id });
    const active = conversation.active_turn_id;
    if (!active || sendLoading) return;
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout>;
    const pending = () => {
      const entry = useChatStreamStore.getState().sessions[conversationId];
      const last = entry?.messages.at(-1);
      if (
        !cancelled &&
        !entry?.isStreaming &&
        entry?.ownerId === userInfo.id &&
        last?.turn_id === active &&
        !last.released &&
        last.role === MessageType.User
      )
        return entry;
    };
    const poll = async () => {
      if (!pending()) return;
      state.patchSession(conversationId, { paused: true });
      try {
        const turn = await fetchTurn(
          conversation.chat_id,
          conversationId,
          active,
        );
        const entry = pending();
        if (!entry) return;
        if (
          turn.released ||
          turn.creation === 'deleted' ||
          turn.creation === 'not_found'
        ) {
          const messages = await fetchSessionHistory(
            conversation.chat_id,
            conversationId,
          );
          const latest = pending();
          if (latest)
            state.patchSession(conversationId, {
              messages: mergeLocalMessageState(
                buildMessageListWithUuid(messages),
                latest.messages,
              ),
              paused: true,
              priority: undefined,
              dispatchBlocked: turn.creation === 'created' && !turn.saved,
            });
          return;
        }
        const next = entry.messages.slice();
        next[next.length - 1] = { ...next[next.length - 1], ...turn };
        state.patchSession(conversationId, { messages: next, paused: true });
      } catch {
        if (!pending()) return;
      }
      timer = setTimeout(poll, 2000);
    };
    // Let the history effect below install the question before the first lookup.
    timer = setTimeout(poll, 0);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [
    conversation.id,
    conversation.chat_id,
    conversation.active_turn_id,
    conversation.messages,
    conversationId,
    canSend,
    userInfo.id,
    sendLoading,
  ]);

  useEffect(() => {
    // Skip when the conversation prop is stale — its id doesn't match the
    // URL's current conversationId. This happens during a switch (e.g.
    // clicking "+" to create a new session): child effects fire before the
    // parent's clear/load effect, so for one render the prop still holds the
    // previous conversation's messages. Applying them here would leak the old
    // conversation's content into the newly switched (or new) conversation.
    if (conversation?.id && conversation.id !== conversationId) return;

    const messages = conversation?.messages;
    if (Array.isArray(messages)) {
      // hydrateFromServer is a no-op while a stream is in flight, and rejects a
      // server list shorter than the local one, so it can never truncate an
      // answer the server hasn't persisted yet.
      hydrateFromServer(conversationId, messages);
    }
  }, [
    conversation?.messages,
    conversation?.id,
    conversationId,
    hydrateFromServer,
  ]);

  return (
    <section className="flex h-full min-w-0 flex-col gap-4">
      <div
        ref={messageContainerRef}
        className="p-5 flex-1 overflow-auto min-h-0 scrollbar-auto"
      >
        <VirtualMessageList
          className="mx-auto w-full max-w-[clamp(780px,60%,1120px)]"
          items={messages ?? []}
          virtualizer={virtualizer}
          renderItem={(message, i) => (
            <ChatMessageRow
              showProcess={
                !!message.turn_id &&
                (message.role === MessageType.Assistant ||
                  messages[i + 1]?.turn_id !== message.turn_id)
              }
              chatId={currentDialog.id}
              sessionId={conversationId}
              userId={userInfo.id}
              canSend={canSend}
              loading={
                message.role === MessageType.Assistant &&
                sendLoading &&
                (messages?.length ?? 0) - 1 === i
              }
              nickname={userInfo.nickname}
              avatar={userInfo.avatar}
              avatarDialog={currentDialog.icon}
              item={message}
              reference={messageReferences.get(message) ?? EmptyReference}
              clickDocumentButton={clickDocumentButton}
              index={i}
              isLast={(messages?.length ?? 0) - 1 === i}
              removeMessageById={
                isReadOnlyConversation || !sessionAccess.canDeleteMessages
                  ? undefined
                  : removeMessageById
              }
              showLikeButton={
                !isReadOnlyConversation && sessionAccess.canFeedback
              }
              deleteDisabled={message.awaitingServerId}
              regenerateMessage={
                !canSend || hasQueue || restoring
                  ? undefined
                  : regenerateMessage
              }
              sendLoading={sendLoading}
            />
          )}
        />
      </div>

      <div className="p-5 pt-0">
        <div className="mx-auto w-full max-w-[clamp(780px,60%,1120px)]">
          {canSend && (
            <ChatQueue
              key={conversationId}
              sessionId={conversationId}
              chat={currentDialog}
              restoring={restoring}
              userId={userInfo.id}
            />
          )}
          <NextMessageInput
            allowDraft
            allowQueue={
              queueReady &&
              (sendLoading
                ? messages.at(-1)?.turn_view_version === 1 &&
                  messages.at(-1)?.queue_enabled !== false
                : hasQueue)
            }
            disabled={!canSend}
            sendDisabled={
              sendDisabled ||
              !!restoring ||
              !canSend ||
              (hasQueue && !queueReady)
            }
            sendLoading={sendLoading}
            value={value}
            resize="vertical"
            onInputChange={handleInputChange}
            onPressEnter={handlePressEnter}
            onSendQueued={restoring ? undefined : sendQueuedMessage}
            conversationId={conversationId}
            createConversationBeforeUploadDocument={
              createConversationBeforeUploadDocument
            }
            stopOutputMessage={stopOutputMessage}
            onUpload={handleUploadFile}
            isUploading={isUploading}
            removeFile={removeFile}
            showReasoning
            showInternet={showInternet}
          />
        </div>
        {visible && (
          <PdfSheet
            visible={visible}
            hideModal={hideModal}
            documentId={documentId}
            chunk={selectedChunk}
          ></PdfSheet>
        )}
      </div>
    </section>
  );
}
