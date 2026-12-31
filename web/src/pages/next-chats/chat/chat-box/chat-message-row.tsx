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

import MessageItem from '@/components/message-item';
import type {
  IMessage,
  IReference,
  IReferenceChunk,
  Message,
} from '@/interfaces/database/chat';
import { memo } from 'react';
import { ChatTurnView } from '../../chat-stream/turn-view';
import { isLiveTurnPhase } from '../../chat-stream/utils';
import { ChatWorkingBar } from '../../chat-stream/working-bar';

interface ChatMessageRowProps {
  message: IMessage;
  index: number;
  isLast: boolean;
  showProcessView: boolean;
  isLiveAnswer: boolean;
  isRestoringTurn?: boolean;
  sendLoading: boolean;
  chatId: string;
  sessionId: string;
  userId: string;
  nickname?: string;
  avatar?: string;
  avatarDialog?: string | null;
  reference: IReference;
  clickDocumentButton?: (documentId: string, chunk: IReferenceChunk) => void;
  canSend: boolean;
  showLikeButton: boolean;
  removeMessageById?: (messageId: string) => void;
  regenerateMessage?: (message: Message) => void;
  highlighted: boolean;
}

/**
 * Memoized row wrapper so historical messages never re-render when the active
 * trailing assistant message flushes streaming chunks every 60ms.
 */
export const ChatMessageRow = memo(function ChatMessageRow({
  message,
  index,
  isLast,
  showProcessView,
  isLiveAnswer,
  isRestoringTurn = false,
  sendLoading,
  chatId,
  sessionId,
  userId,
  nickname,
  avatar,
  avatarDialog,
  reference,
  clickDocumentButton,
  canSend,
  showLikeButton,
  removeMessageById,
  regenerateMessage,
  highlighted,
}: ChatMessageRowProps) {
  // Only treat `message.phase` as live when an active lifecycle (streaming or
  // server-turn polling) is tracking this turn; otherwise a disconnected stream
  // whose reconciliation failed would leave the working bar stuck running.
  const isTurnLive =
    (isLiveAnswer || isRestoringTurn) &&
    (!message.turn_id || isLiveTurnPhase(message.phase ?? message.status));

  const processView = showProcessView ? (
    <ChatTurnView
      key={`${userId}/${sessionId}/${message.turn_id}/${canSend}`}
      item={message}
      live={isTurnLive}
      chatId={chatId}
      sessionId={sessionId}
      userId={userId}
      reference={reference}
      clickDocumentButton={clickDocumentButton}
      canSend={canSend}
    />
  ) : undefined;

  const footerView = isTurnLive ? (
    <ChatWorkingBar item={message} loading={isLiveAnswer} />
  ) : undefined;

  return (
    <MessageItem
      processView={processView}
      footerView={footerView}
      loading={isLiveAnswer}
      nickname={nickname}
      avatar={avatar}
      avatarDialog={avatarDialog}
      item={message}
      reference={reference}
      clickDocumentButton={clickDocumentButton}
      index={index}
      isLast={isLast}
      highlighted={highlighted}
      removeMessageById={removeMessageById}
      showLikeButton={showLikeButton}
      deleteDisabled={message.awaitingServerId}
      regenerateMessage={regenerateMessage}
      sendLoading={sendLoading}
    />
  );
});
