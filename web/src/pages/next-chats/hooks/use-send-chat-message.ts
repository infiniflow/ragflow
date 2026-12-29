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

import { NextMessageInputOnPressEnterParameter } from '@/components/message-input/next';
import { MessageType } from '@/constants/chat';
import { useHandleMessageInputChange } from '@/hooks/logic-hooks';
import {
  useRefreshChatTitle,
  useFetchChat,
  useGetChatSearchParams,
} from '@/hooks/use-chat-request';
import { useVirtualMessages } from '@/hooks/use-virtual-messages';
import { buildMessageListWithUuid } from '@/utils/chat';
import { IMessage, Message } from '@/interfaces/database/chat';
import notification from '@/utils/notification';
import { type RefObject, useCallback, useEffect, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router';
import { v4 as uuid } from 'uuid';
import {
  runChatCompletionStream,
  queueMessage,
  sendNow,
  stopTurn,
} from '../chat-stream/run-stream';
import {
  type QueuedMessage,
  useChatStreamMessages,
  useChatStreamStore,
  useIsChatStreaming,
} from '../chat-stream/store';
import { resolveResendOptions } from '../utils';
import { useCreateConversationBeforeSendMessage } from './use-chat-url';
import { useSmartAutoScroll } from './use-smart-auto-scroll';
import { useFindPrologueFromDialogList } from './use-select-conversation-list';
import { useUploadFile } from './use-upload-file';

// Include next-line (U+0085) alongside JavaScript whitespace and BOM.
function trimChatPreview(text: string) {
  const space = /[\s\u0085]/u;
  let start = 0;
  let end = text.length;
  while (start < end && space.test(text[start])) start++;
  while (end > start && space.test(text[end - 1])) end--;
  return text.slice(start, end);
}

/**
 * Subscribes to the current conversation's entry in the chat stream store and
 * seeds the prologue for a brand new session. Because the store lives at module
 * level, an in-flight stream keeps updating it while this page is unmounted, so
 * switching back re-attaches to the still-running stream.
 */
export const useCurrentChatSession = () => {
  const { conversationId, isNew } = useGetChatSearchParams();
  const { id: dialogId } = useParams();
  const prologue = useFindPrologueFromDialogList();

  const messages = useChatStreamMessages(conversationId);
  const isStreaming = useIsChatStreaming(conversationId);

  const messageContainerRef = useRef<HTMLDivElement>(null);
  const { virtualizer, scrollToBottom } = useVirtualMessages(
    messages,
    messageContainerRef,
    { resetKey: conversationId, disableAutoFollow: true },
  );

  const ensureSession = useChatStreamStore((state) => state.ensureSession);
  const seedPrologue = useChatStreamStore((state) => state.seedPrologue);

  useEffect(() => {
    if (!conversationId) return;
    ensureSession(conversationId, dialogId ?? '');
  }, [conversationId, dialogId, ensureSession]);

  useEffect(() => {
    if (!conversationId || isNew !== 'true') return;
    seedPrologue(conversationId, dialogId ?? '', prologue ?? '');
  }, [conversationId, dialogId, isNew, prologue, seedPrologue]);

  return {
    messages,
    isStreaming,
    virtualizer,
    messageContainerRef,
    scrollToBottom,
  };
};

export const useSendMessage = (
  userId: string,
  activeTurnId?: string,
  composerRef?: RefObject<HTMLDivElement>,
  trailingSpacerRef?: RefObject<HTMLDivElement>,
) => {
  const { conversationId } = useGetChatSearchParams();
  const { t } = useTranslation();
  const refreshTitle = useRefreshChatTitle();
  const { handleInputChange, value, setValue } = useHandleMessageInputChange();

  const { handleUploadFile, isUploading, removeFile, files, clearFiles } =
    useUploadFile();

  const { id: chatId } = useParams();
  const { data: currentDialog } = useFetchChat();
  const { messages, isStreaming, virtualizer, messageContainerRef } =
    useCurrentChatSession();

  const appendQuestion = useChatStreamStore((state) => state.appendQuestion);
  const removeMessageFromStore = useChatStreamStore(
    (state) => state.removeMessageById,
  );
  const hydrateFromServer = useChatStreamStore(
    (state) => state.hydrateFromServer,
  );
  const makeEntry = useCallback(
    (
      sessionId: string,
      message: IMessage,
      options: NextMessageInputOnPressEnterParameter,
    ): QueuedMessage => ({
      sessionId,
      chatId: chatId ?? '',
      refreshTitle,
      userId,
      clientMessageId: message.id,
      question: message.content,
      files: message.files,
      tenantId: currentDialog.tenant_id,
      modelId: currentDialog.llm_id,
      datasets: [...(currentDialog.dataset_ids ?? [])],
      configVersion: currentDialog.config_version,
      llmSetting: { ...currentDialog.llm_setting },
      enableThinking: options.enableThinking,
      enableInternet: options.enableInternet,
    }),
    [chatId, userId, currentDialog, refreshTitle],
  );

  const last = messages.at(-1);
  const restoring =
    !!activeTurnId &&
    !isStreaming &&
    last?.turn_id === activeTurnId &&
    last.role === MessageType.User &&
    !last.released &&
    last.status !== 'failed';

  const sendMessage = useCallback(
    async ({
      message,
      currentConversationId,
      enableInternet,
      enableThinking,
    }: {
      message: IMessage;
      currentConversationId?: string;
    } & NextMessageInputOnPressEnterParameter) => {
      const sessionId = currentConversationId ?? conversationId;

      const { ok, aborted } = await runChatCompletionStream({
        ...makeEntry(sessionId, message, { enableThinking, enableInternet }),
        conversationId: sessionId,
      });
      if (!ok && !aborted)
        notification.error({ message: t('message.requestError') });
    },
    [conversationId, makeEntry, t],
  );

  const removeMessageById = useCallback(
    (messageId: string) => {
      removeMessageFromStore(conversationId, messageId);
    },
    [conversationId, removeMessageFromStore],
  );

  const { isAtBottom, scrollNewTurnToTop, pauseAutoFollow, jumpToBottom } =
    useSmartAutoScroll({
      conversationId,
      messages,
      isStreaming,
      containerRef: messageContainerRef,
      composerRef,
      trailingSpacerRef,
      virtualizer,
    });

  // Regenerating re-asks the same question as a new turn instead of rewriting
  // the original exchange, so every earlier answer stays in the transcript.
  const regenerateMessage = useCallback(
    (message: Message) => {
      if (
        !userId ||
        restoring ||
        isStreaming ||
        useChatStreamStore.getState().sessions[conversationId]?.queue?.length
      )
        return;

      const questionMessage: IMessage = {
        content: message.content,
        files: message.files,
        id: uuid(),
        role: MessageType.User,
        conversationId,
      };

      scrollNewTurnToTop(conversationId, questionMessage.id);
      appendQuestion(conversationId, questionMessage);
      sendMessage({
        message: questionMessage,
        ...resolveResendOptions(
          useChatStreamStore.getState().sessions[conversationId]?.lastOptions ??
            {},
        ),
      });
    },
    [
      conversationId,
      userId,
      isStreaming,
      appendQuestion,
      sendMessage,
      scrollNewTurnToTop,
      restoring,
    ],
  );

  const { createConversationBeforeSendMessage } =
    useCreateConversationBeforeSendMessage();

  const handlePressEnter = useCallback(
    async ({
      enableThinking,
      enableInternet,
      immediate,
    }: NextMessageInputOnPressEnterParameter) => {
      const question = trimChatPreview(value);
      if (!userId || restoring || !question || isUploading) return;
      const entry = useChatStreamStore.getState().sessions[conversationId];
      if (entry?.isStreaming || entry?.queue?.length) {
        if (entry.isStreaming && entry.messages.at(-1)?.turn_view_version !== 1)
          return;
        const message = makeEntry(
          conversationId,
          { content: question, files, id: uuid(), role: MessageType.User },
          { enableThinking, enableInternet },
        );
        if (!queueMessage(message)) return;
        setValue('');
        clearFiles();
        if (immediate) void sendNow(conversationId, message.clientMessageId);
        return;
      }

      const name = trimChatPreview(Array.from(question).slice(0, 30).join(''));
      const data = await createConversationBeforeSendMessage(name);

      if (data === undefined) {
        return;
      }

      const { targetConversationId, currentMessages } = data;

      // The await above can span a conversation switch, and the target session
      // may already have a stream running.
      if (
        useChatStreamStore.getState().sessions[targetConversationId]
          ?.isStreaming
      ) {
        return;
      }

      const id = uuid();

      const questionMessage: IMessage = {
        content: value,
        files,
        id,
        role: MessageType.User,
        conversationId: targetConversationId,
      };

      // A brand new conversation is persisted under a server-generated id, so
      // the prologue seeded on the temporary id doesn't carry over. Seed the
      // real session from the server's list (which holds just the prologue)
      // BEFORE appending the question — hydrating afterwards would pass the
      // authority check (not streaming yet) and wipe the question and
      // placeholder that were just appended.
      if (currentMessages.length > 0) {
        hydrateFromServer(
          targetConversationId,
          buildMessageListWithUuid(currentMessages),
        );
      }

      // Smoothly glide the newly submitted user message to the top of the
      // viewport with a dynamic bottom runway (Gemini-style).
      scrollNewTurnToTop(targetConversationId, id);

      // Route the question to the conversation it was asked in, not whichever
      // is currently displayed.
      appendQuestion(targetConversationId, questionMessage);

      setValue('');
      void sendMessage({
        currentConversationId: targetConversationId,
        message: {
          id,
          content: question,
          role: MessageType.User,
          files,
          conversationId: targetConversationId,
        },
        enableInternet,
        enableThinking,
      });

      clearFiles();
    },
    [
      value,
      restoring,
      userId,
      isUploading,
      conversationId,
      makeEntry,
      createConversationBeforeSendMessage,
      scrollNewTurnToTop,
      appendQuestion,
      hydrateFromServer,
      files,
      clearFiles,
      setValue,
      sendMessage,
    ],
  );

  const stopOutputMessage = useCallback(() => {
    void stopTurn(conversationId);
  }, [conversationId]);

  const sendQueuedMessage = useCallback(() => {
    const first =
      useChatStreamStore.getState().sessions[conversationId]?.queue?.[0];
    if (
      first &&
      first.userId === userId &&
      first.tenantId === currentDialog.tenant_id &&
      first.chatId === chatId
    ) {
      void sendNow(conversationId, first.clientMessageId);
    }
  }, [conversationId, userId, currentDialog.tenant_id, chatId]);

  return {
    handlePressEnter,
    hasAttachments: files.length > 0,
    handleInputChange,
    value,
    setValue,
    regenerateMessage,
    sendLoading: isStreaming,
    restoring,
    virtualizer,
    messageContainerRef,
    messages,
    removeMessageById,
    handleUploadFile,
    isUploading,
    removeFile,
    hydrateFromServer,
    stopOutputMessage,
    sendQueuedMessage,
    isAtBottom,
    jumpToBottom,
    pauseAutoFollow,
  };
};
