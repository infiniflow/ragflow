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
import message from '@/components/ui/message';
import { MessageType, SharedFrom } from '@/constants/chat';
import {
  useHandleMessageInputChange,
  useSelectDerivedMessages,
  useSendMessageWithSse,
} from '@/hooks/logic-hooks';
import { useFetchExternalChatInfo } from '@/hooks/use-chat-request';
import { Message } from '@/interfaces/database/chat';
import { useChatPrediction } from './use-chat-prediction';
import { get } from 'lodash';
import trim from 'lodash/trim';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useSearchParams } from 'react-router';
import { v4 as uuid } from 'uuid';

const isCompletionError = (res: any) =>
  res &&
  (res?.error ||
    res?.response === undefined ||
    res?.response?.status !== 200 ||
    res?.data?.code !== 0);

export const useSendButtonDisabled = (value: string) => {
  return trim(value) === '';
};

export const useGetSharedChatSearchParams = () => {
  const [searchParams] = useSearchParams();
  // useSearchParams returns a new object each render. Key the memo on the
  // serialized query so the handshake effect does not fire on every render.
  const search = searchParams.toString();
  const data_prefix = 'data_';
  const data = useMemo(
    () =>
      Object.fromEntries(
        Array.from(new URLSearchParams(search).entries())
          .filter(([key]) => key.startsWith(data_prefix))
          .map(([key, value]) => [key.replace(data_prefix, ''), value]),
      ),
    [search],
  );
  return {
    from: searchParams.get('from') as SharedFrom,
    sharedId: searchParams.get('shared_id'),
    locale: searchParams.get('locale'),
    theme: searchParams.get('theme'),
    data,
    visibleAvatar: searchParams.get('visible_avatar')
      ? searchParams.get('visible_avatar') !== '1'
      : true,
  };
};

function sharedTurnId(
  last: Message | undefined,
  from: SharedFrom,
  done: boolean,
) {
  return done &&
    from !== SharedFrom.Agent &&
    last?.role === MessageType.Assistant
    ? last.turn_id
    : undefined;
}

export const useSendSharedMessage = () => {
  const {
    from,
    sharedId: conversationId,
    data,
  } = useGetSharedChatSearchParams();
  const { handleInputChange, value, setValue } = useHandleMessageInputChange();
  const completionUrl = `/api/v1/${from === SharedFrom.Agent ? 'agentbots' : 'chatbots'}/${conversationId}/completions`;
  const { data: chatInfo } = useFetchExternalChatInfo();
  const { send, answer, done, stopOutputMessage } = useSendMessageWithSse();
  const {
    derivedMessages,
    removeLatestMessage,
    addNewestAnswer,
    addNewestOneAnswer,
    addNewestQuestion,
    virtualizer,
    messageContainerRef,
    removeAllMessages,
    removeAllMessagesExceptFirst,
  } = useSelectDerivedMessages();
  const [hasError, setHasError] = useState(false);
  const last = derivedMessages.at(-1);
  const sessionId: string | undefined = get(last, 'session_id');
  const draft = useChatPrediction({
    setValue,
    chatId: conversationId,
    sessionId,
    shared: true,
    lastTurnId: sharedTurnId(last, from, done),
    disabled: hasError || Boolean(value),
  });

  const sendMessage = useCallback(
    async (
      msg: Message,
      id?: string,
      enableThinking?: string,
      enableInternet?: boolean,
    ) => {
      const res = await send(completionUrl, {
        conversation_id: id ?? conversationId,
        quote: true,
        question: msg.content,
        session_id: get(derivedMessages, '0.session_id'),
        reasoning: Number(enableThinking),
        internet: enableInternet,
        ...(chatInfo?.llm_id ? { model_name: chatInfo.llm_id } : {}),
      });

      if (isCompletionError(res)) {
        // cancel loading
        setValue(msg.content);
        if (res?.response?.status === 403 || res?.data?.code === 403) {
          addNewestAnswer({
            answer: `403: ${res?.data?.message || res?.response?.statusText}`,
          });
        } else {
          message.error(res?.error ?? res?.data?.message ?? 'Unknown error');
          removeLatestMessage();
        }
      }
    },
    [
      send,
      completionUrl,
      conversationId,
      derivedMessages,
      setValue,
      removeLatestMessage,
      addNewestAnswer,
      chatInfo,
    ],
  );

  const handleSendMessage = useCallback(
    async (
      message: Message,
      enableThinking?: string,
      enableInternet?: boolean,
    ) => {
      sendMessage(message, undefined, enableThinking, enableInternet);
    },
    [sendMessage],
  );

  const fetchSessionId = useCallback(async () => {
    const payload = { question: '' };
    const ret = await send(completionUrl, { ...payload, ...data });
    if (isCompletionError(ret)) {
      if (ret?.response?.status === 403 || ret?.data?.code === 403) {
        addNewestOneAnswer({
          answer: `403: ${ret?.data?.message || ret?.response?.statusText}`,
        });
      } else {
        message.error(ret?.error ?? ret?.data?.message ?? 'Unknown error');
      }
      setHasError(true);
    }
  }, [send, completionUrl, data, addNewestOneAnswer]);

  useEffect(() => {
    // The handshake persists a session. Cancel it if this mount is discarded.
    const timer = window.setTimeout(fetchSessionId, 0);
    return () => window.clearTimeout(timer);
  }, [fetchSessionId]);

  useEffect(() => {
    if (answer.answer) {
      addNewestAnswer(answer);
    }
  }, [answer, addNewestAnswer]);

  const handlePressEnter = useCallback(
    ({
      enableThinking,
      enableInternet,
    }: NextMessageInputOnPressEnterParameter) => {
      if (trim(value) === '' || !done) return;
      const id = uuid();
      setValue('');
      addNewestQuestion({
        content: value,
        doc_ids: [],
        id,
        role: MessageType.User,
      });
      handleSendMessage(
        {
          content: value.trim(),
          id,
          role: MessageType.User,
        },
        enableThinking,
        enableInternet,
      );
    },
    [addNewestQuestion, done, handleSendMessage, setValue, value],
  );

  return {
    handlePressEnter,
    draft,
    handleInputChange,
    value,
    sendLoading: !done,
    loading: false,
    derivedMessages,
    hasError,
    stopOutputMessage,
    virtualizer,
    messageContainerRef,
    removeAllMessages,
    removeAllMessagesExceptFirst,
  };
};
