import { NextMessageInput } from '@/components/message-input/next';
import { useChatSessionAccess } from '@/ee/pages/next-chats/chat-session-access';
import PdfSheet from '@/components/pdf-drawer';
import { useClickDrawer } from '@/components/pdf-drawer/hooks';
import { VirtualMessageList } from '@/components/virtual-message-list';
import { ChatSessionSource, MessageType } from '@/constants/chat';
import { useFetchChat, useGetChatSearchParams } from '@/hooks/use-chat-request';
import { useFetchUserInfo } from '@/hooks/use-user-setting-request';
import { IClientConversation, IMessage } from '@/interfaces/database/chat';
import { useCallback, useEffect, useRef, useState } from 'react';
import {
  useGetSendButtonDisabled,
  useSendButtonDisabled,
} from '../../hooks/use-button-disabled';
import { useCreateConversationBeforeUploadDocument } from '../../hooks/use-create-conversation';
import { useSendMessage } from '../../hooks/use-send-chat-message';
import { useMessageReferences } from '../../hooks/use-message-references';
import { EmptyReference } from '../../utils';
import { useShowInternet } from '../use-show-internet';
import { ChatQueue } from '../../chat-stream/queue';
import { useChatStreamStore } from '../../chat-stream/store';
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
}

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
    isAtBottom = true,
    jumpToBottom,
    pauseAutoFollow,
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

  const composerWrapperRef = useRef<HTMLDivElement>(null);
  const [highlightedMessageId, setHighlightedMessageId] = useState<
    string | null
  >(null);
  const highlightTimerRef = useRef<number | null>(null);
  const jumpRefineTimerRef = useRef<number | null>(null);

  // Keep the transcript anchored when the composer or queue bar grows/shrinks
  // so the bottom assistant avatar and reply are never covered by the input.
  useEffect(() => {
    const wrapper = composerWrapperRef.current;
    const container = messageContainerRef.current;
    if (!wrapper || !container || typeof ResizeObserver === 'undefined') return;
    let previousHeight = wrapper.clientHeight;
    const observer = new ResizeObserver(() => {
      const delta = wrapper.clientHeight - previousHeight;
      previousHeight = wrapper.clientHeight;
      if (delta !== 0) {
        container.scrollTop += delta;
      }
    });
    observer.observe(wrapper);
    return () => observer.disconnect();
  }, [messageContainerRef]);

  useEffect(() => {
    return () => {
      if (highlightTimerRef.current !== null) {
        window.clearTimeout(highlightTimerRef.current);
      }
      if (jumpRefineTimerRef.current !== null) {
        window.clearTimeout(jumpRefineTimerRef.current);
      }
    };
  }, []);

  const handleJumpToMessage = useCallback(
    (messageIndex: number, messageId: string) => {
      pauseAutoFollow?.();
      if (virtualizer && typeof virtualizer.scrollToIndex === 'function') {
        virtualizer.scrollToIndex(messageIndex, {
          align: 'start',
          behavior: 'smooth',
        });
        // Re-align once after far unmeasured items render and settle their heights.
        if (jumpRefineTimerRef.current !== null) {
          window.clearTimeout(jumpRefineTimerRef.current);
        }
        jumpRefineTimerRef.current = window.setTimeout(() => {
          jumpRefineTimerRef.current = null;
          virtualizer.scrollToIndex(messageIndex, {
            align: 'start',
            behavior: 'auto',
          });
        }, 260);
      }

      setHighlightedMessageId(messageId);
      if (highlightTimerRef.current !== null) {
        window.clearTimeout(highlightTimerRef.current);
      }
      highlightTimerRef.current = window.setTimeout(() => {
        highlightTimerRef.current = null;
        setHighlightedMessageId(null);
      }, 1100);
    },
    [pauseAutoFollow, virtualizer],
  );

  const handleJumpToBottom = useCallback(() => {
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
          if (pending())
            state.patchSession(conversationId, {
              messages: buildMessageListWithUuid(messages),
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

      return (
        <ChatMessageRow
          message={message}
          index={i}
          isLast={isLast}
          showProcessView={showProcessView}
          isLiveAnswer={isLiveAnswer}
          sendLoading={sendLoading}
          chatId={currentDialog.id}
          sessionId={conversationId}
          userId={userInfo.id}
          nickname={userInfo.nickname}
          avatar={userInfo.avatar}
          avatarDialog={currentDialog.icon}
          reference={messageReferences.get(message) ?? EmptyReference}
          clickDocumentButton={clickDocumentButton}
          canSend={canSend}
          showLikeButton={showLikeButton}
          removeMessageById={effectiveRemoveMessageById}
          regenerateMessage={effectiveRegenerateMessage}
          highlighted={
            message.role === MessageType.User &&
            highlightedMessageId === message.id
          }
        />
      );
    },
    [
      messages,
      sendLoading,
      currentDialog.id,
      currentDialog.icon,
      conversationId,
      userInfo.id,
      userInfo.nickname,
      userInfo.avatar,
      messageReferences,
      clickDocumentButton,
      canSend,
      showLikeButton,
      effectiveRemoveMessageById,
      effectiveRegenerateMessage,
      highlightedMessageId,
    ],
  );

  return (
    <section className="relative flex h-full min-w-0 flex-col">
      <div className="relative flex min-h-0 flex-1 flex-col">
        <div
          ref={messageContainerRef}
          className="min-h-0 flex-1 overflow-auto px-5 pt-4 pb-8 scrollbar-auto"
        >
          <VirtualMessageList
            className="mx-auto w-full max-w-[clamp(780px,60%,1120px)]"
            items={messages ?? []}
            virtualizer={virtualizer}
            renderItem={renderMessageItem}
          />
        </div>

        <ChatTimelineRail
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
