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
import { ontologyBindingActive } from '@/pages/next-chats/chat/app-settings/ontology-binding';
import { useChatSessionAccess } from '@/ee/pages/next-chats/chat-session-access';
import PdfSheet from '@/components/pdf-drawer';
import { useClickDrawer } from '@/components/pdf-drawer/hooks';
import { VirtualMessageList } from '@/components/virtual-message-list';
import { ChatSessionSource, MessageType } from '@/constants/chat';
import { useFetchChat, useGetChatSearchParams } from '@/hooks/use-chat-request';
import { useFetchUserInfo } from '@/hooks/use-user-setting-request';
import {
  IClientConversation,
  IMessage,
  IReferenceChunk,
} from '@/interfaces/database/chat';
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { Info } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import {
  useGetSendButtonDisabled,
  useSendButtonDisabled,
} from '../../hooks/use-button-disabled';
import { useCreateConversationBeforeUploadDocument } from '../../hooks/use-create-conversation';
import { useChatPrediction } from '../../hooks/use-chat-prediction';
import { useSendMessage } from '../../hooks/use-send-chat-message';
import { useMessageReferences } from '../../hooks/use-message-references';
import { EmptyReference } from '../../utils';
import { useShowInternet } from '../use-show-internet';
import { ChatQueue } from '../../chat-stream/queue';
import { useChatStreamStore } from '../../chat-stream/store';
import { mergeLocalFiles } from '../../chat-stream/utils';
import {
  fetchSessionHistory,
  fetchTurn,
} from '@/services/chat-completion-stream';
import { buildMessageListWithUuid } from '@/utils/chat';
import { ChatMessageRow } from './chat-message-row';
import { ChatTimelineRail } from './chat-timeline-rail';
import { ScrollToBottomButton } from './scroll-to-bottom-button';

interface IProps {
  conversation: IClientConversation;
  onOpenReference?: (documentId: string, chunk: IReferenceChunk) => void;
}

export function SingleChatBox({ conversation, onOpenReference }: IProps) {
  const { t } = useTranslation();
  const { data: userInfo } = useFetchUserInfo();
  const composerWrapperRef = useRef<HTMLDivElement>(null);
  const trailingSpacerRef = useRef<HTMLDivElement>(null);
  const {
    value,
    setValue,
    hasAttachments,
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
    isAtBottom = true,
    jumpToBottom,
    pauseAutoFollow,
  } = useSendMessage(
    userInfo.id,
    conversation.active_turn_id,
    composerWrapperRef,
    trailingSpacerRef,
  );
  const { data: currentDialog } = useFetchChat();
  const knowledgeLayerActive = ontologyBindingActive(
    currentDialog.prompt_config?.ontology,
  );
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
  const handleOpenReference = onOpenReference ?? clickDocumentButton;

  const showInternet = useShowInternet();

  const messageReferences = useMessageReferences(messages);
  const canSend =
    !!userInfo.id &&
    !disabled &&
    !isReadOnlyConversation &&
    sessionAccess.canSend;

  const draft = useChatPrediction({
    setValue,
    chatId: currentDialog.id,
    sessionId: conversationId,
    lastTurnId: messages.at(-1)?.turn_id,
    disabled: [
      value,
      isUploading,
      hasAttachments,
      conversation.id !== conversationId,
      !canSend,
      restoring,
      sendLoading,
      hasQueue,
    ].some(Boolean),
  });

  const [highlightedTarget, setHighlightedTarget] = useState<{
    conversationId: string;
    messageId: string;
  } | null>(null);
  const highlightedMessageId =
    highlightedTarget?.conversationId === conversationId
      ? highlightedTarget.messageId
      : null;
  const highlightTimerRef = useRef<number | null>(null);
  const jumpRefineTimerRef = useRef<number | null>(null);
  const messagesRef = useRef(messages);
  useLayoutEffect(() => {
    messagesRef.current = messages;
  });

  useEffect(() => {
    return () => {
      if (jumpRefineTimerRef.current !== null) {
        window.clearTimeout(jumpRefineTimerRef.current);
        jumpRefineTimerRef.current = null;
      }
    };
  }, [conversationId]);

  useEffect(() => {
    return () => {
      if (highlightTimerRef.current !== null) {
        window.clearTimeout(highlightTimerRef.current);
        highlightTimerRef.current = null;
      }
    };
  }, []);

  // Cancel any pending timeline realignment if the user manually scrolls the
  // transcript within the 260ms settle window.
  useEffect(() => {
    const container = messageContainerRef.current;
    if (!container) return;
    const cancelRefine = () => {
      if (jumpRefineTimerRef.current !== null) {
        window.clearTimeout(jumpRefineTimerRef.current);
        jumpRefineTimerRef.current = null;
      }
    };
    const handleWheel = (event: WheelEvent) => {
      if (
        event.deltaX !== 0 &&
        Math.abs(event.deltaX) > Math.abs(event.deltaY)
      ) {
        return;
      }
      cancelRefine();
    };
    container.addEventListener('wheel', handleWheel, { passive: true });
    container.addEventListener('touchstart', cancelRefine, { passive: true });
    container.addEventListener('pointerdown', cancelRefine);
    return () => {
      container.removeEventListener('wheel', handleWheel);
      container.removeEventListener('touchstart', cancelRefine);
      container.removeEventListener('pointerdown', cancelRefine);
    };
  }, [messageContainerRef]);

  const handleJumpToMessage = useCallback(
    (messageIndex: number, messageId: string) => {
      pauseAutoFollow?.();
      if (virtualizer && typeof virtualizer.scrollToIndex === 'function') {
        virtualizer.scrollToIndex(messageIndex, {
          align: 'start',
          behavior: prefersReducedMotion() ? 'auto' : 'smooth',
        });
        // Re-align once after far unmeasured items render and settle their heights.
        if (jumpRefineTimerRef.current !== null) {
          window.clearTimeout(jumpRefineTimerRef.current);
        }
        jumpRefineTimerRef.current = window.setTimeout(() => {
          jumpRefineTimerRef.current = null;
          const resolvedIndex = (messagesRef.current ?? []).findIndex(
            (msg) =>
              msg.role === MessageType.User &&
              (msg.clientKey ?? msg.id) === messageId,
          );
          if (resolvedIndex < 0) return;
          pauseAutoFollow?.();
          virtualizer.scrollToIndex(resolvedIndex, {
            align: 'start',
            behavior: 'auto',
          });
        }, 260);
      }

      setHighlightedTarget({ conversationId, messageId });
      if (highlightTimerRef.current !== null) {
        window.clearTimeout(highlightTimerRef.current);
      }
      highlightTimerRef.current = window.setTimeout(() => {
        highlightTimerRef.current = null;
        setHighlightedTarget(null);
      }, 1100);
    },
    [conversationId, pauseAutoFollow, virtualizer],
  );

  const handleJumpToBottom = useCallback(() => {
    if (jumpRefineTimerRef.current !== null) {
      window.clearTimeout(jumpRefineTimerRef.current);
      jumpRefineTimerRef.current = null;
    }
    jumpToBottom?.();
  }, [jumpToBottom]);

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
        prediction: undefined,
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
          const currentEntry = pending();
          if (currentEntry)
            state.patchSession(conversationId, {
              messages: mergeLocalFiles(
                buildMessageListWithUuid(messages),
                currentEntry.messages,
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

  const effectiveRemoveMessageById =
    isReadOnlyConversation || !sessionAccess.canDeleteMessages
      ? undefined
      : removeMessageById;
  const effectiveRegenerateMessage =
    !canSend || hasQueue || restoring ? undefined : regenerateMessage;
  const showLikeButton = !isReadOnlyConversation && sessionAccess.canFeedback;

  const renderMessageItem = useCallback(
    (message: IMessage, i: number) => {
      const listLength = messages?.length ?? 0;
      const isLast = listLength - 1 === i;
      const showProcessView = Boolean(
        message.turn_id &&
        (message.role === MessageType.Assistant ||
          messages[i + 1]?.turn_id !== message.turn_id),
      );
      const isLiveAnswer =
        message.role === MessageType.Assistant && sendLoading && isLast;
      const isRestoringTurn =
        Boolean(restoring) &&
        isLast &&
        message.turn_id === conversation.active_turn_id;

      return (
        <ChatMessageRow
          message={message}
          index={i}
          isLast={isLast}
          showProcessView={showProcessView}
          isLiveAnswer={isLiveAnswer}
          isRestoringTurn={isRestoringTurn}
          sendLoading={sendLoading}
          chatId={currentDialog.id}
          sessionId={conversationId}
          userId={userInfo.id}
          nickname={userInfo.nickname}
          avatar={userInfo.avatar}
          avatarDialog={currentDialog.icon}
          reference={messageReferences.get(message) ?? EmptyReference}
          clickDocumentButton={handleOpenReference}
          canSend={canSend}
          showLikeButton={showLikeButton}
          removeMessageById={effectiveRemoveMessageById}
          regenerateMessage={effectiveRegenerateMessage}
          highlighted={
            message.role === MessageType.User &&
            highlightedMessageId === (message.clientKey ?? message.id)
          }
        />
      );
    },
    [
      messages,
      sendLoading,
      restoring,
      conversation.active_turn_id,
      currentDialog.id,
      currentDialog.icon,
      conversationId,
      userInfo.id,
      userInfo.nickname,
      userInfo.avatar,
      messageReferences,
      handleOpenReference,
      canSend,
      showLikeButton,
      effectiveRemoveMessageById,
      effectiveRegenerateMessage,
      highlightedMessageId,
    ],
  );

  return (
    <section className="relative flex h-full w-full min-w-[400px] flex-col">
      <div className="relative flex min-h-0 flex-1 flex-col">
        <div
          ref={messageContainerRef}
          className="min-h-0 flex-1 overflow-x-hidden overflow-y-auto px-5 pt-4 pb-8 scrollbar-auto xl:pr-10"
        >
          <VirtualMessageList
            className="mx-auto w-full max-w-[clamp(780px,60%,1120px)]"
            items={messages ?? []}
            virtualizer={virtualizer}
            renderItem={renderMessageItem}
          />
          <div
            ref={trailingSpacerRef}
            aria-hidden="true"
            data-testid="chat-turn-spacer"
            className="shrink-0"
            style={{ height: 0 }}
          />
        </div>

        <ChatTimelineRail
          key={conversationId}
          messages={messages ?? []}
          virtualizer={virtualizer}
          containerRef={messageContainerRef}
          isStreaming={sendLoading}
          onJumpToMessage={handleJumpToMessage}
          onJumpToBottom={handleJumpToBottom}
        />

        <div className="pointer-events-none absolute inset-x-0 bottom-2 z-10 px-5">
          <div className="mx-auto w-full max-w-[clamp(780px,60%,1120px)]">
            <ScrollToBottomButton
              visible={!isAtBottom && (messages?.length ?? 0) > 0}
              isStreaming={sendLoading}
              onClick={handleJumpToBottom}
            />
          </div>
        </div>
      </div>

      <div ref={composerWrapperRef} className="shrink-0 px-5 pt-2 pb-5">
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
          {knowledgeLayerActive && (
            <p
              data-testid="chat-ontology-agentic-hint"
              className="mb-1.5 flex items-center gap-1.5 px-1 text-xs text-text-secondary"
            >
              <Info className="size-3.5 shrink-0" />
              <span>{t('chat.knowledgeLayerActiveHint')}</span>
            </p>
          )}
          <NextMessageInput
            {...draft}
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
        {!onOpenReference && visible && (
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

function prefersReducedMotion(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches
  );
}
