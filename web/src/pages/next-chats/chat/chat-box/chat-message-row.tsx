import MessageItem from '@/components/message-item';
import { MessageType } from '@/constants/chat';
import type {
  IMessage,
  IReference,
  IReferenceChunk,
  Message,
} from '@/interfaces/database/chat';
import { memo } from 'react';
import { ChatTurnView } from '../../chat-stream/turn-view';
import { ChatWorkingBar } from '../../chat-stream/working-bar';

interface ChatMessageRowProps {
  message: IMessage;
  index: number;
  isLast: boolean;
  showProcessView: boolean;
  isLiveAnswer: boolean;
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
  const isAssistant = message.role === MessageType.Assistant;
  const isTurnLive =
    isLiveAnswer ||
    (isAssistant &&
      (message.phase === 'running' ||
        message.phase === 'starting' ||
        message.phase === 'waiting_input' ||
        message.phase === 'stopping'));

  const processView = showProcessView ? (
    <ChatTurnView
      key={`${userId}/${sessionId}/${message.turn_id}/${canSend}`}
      item={message}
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
