import { MessageType } from '@/constants/chat';
import { IAnswer, IMessage } from '@/interfaces/database/chat';
import { buildMessageUuid } from '@/utils/chat';
import { omit } from 'lodash';
import { PrologueMessageIdPrefix } from './constants';

/** Builds the assistant message that replaces the trailing placeholder. */
export function buildAssistantMessageFromAnswer(answer: IAnswer): IMessage {
  return {
    role: MessageType.Assistant,
    content: answer.answer,
    reference: answer.reference,
    id: buildMessageUuid({ id: answer.id, role: MessageType.Assistant }),
    prompt: answer.prompt,
    audio_binary: answer.audio_binary,
    ...omit(answer, 'reference'),
  } as IMessage;
}

/**
 * Builds the user question plus the empty assistant placeholder that the
 * streamed answer will progressively fill in.
 */
export function buildQuestionAndPlaceholder(message: IMessage): IMessage[] {
  const id = buildMessageUuid(message);
  return [
    {
      ...message,
      id,
      awaitingServerId: true,
      renderKey: 'user_' + id,
    },
    {
      role: MessageType.Assistant,
      content: '',
      conversationId: message.conversationId,
      id,
      renderKey: 'assistant_' + id,
    },
  ];
}

/** Keep client display keys and local files when history IDs are reconciled. */
export function mergeLocalMessageState(
  serverMessages: IMessage[],
  localMessages: IMessage[],
): IMessage[] {
  const localById = new Map(
    localMessages
      .filter((message) => message.files?.length || message.renderKey)
      .map((message) => [message.role + '_' + message.id, message]),
  );

  if (localById.size === 0) return serverMessages;

  return serverMessages.map((message) => {
    const local = localById.get(message.role + '_' + message.id);
    if (!local) return message;
    return {
      ...message,
      files: local.files?.length ? local.files : message.files,
      renderKey: local.renderKey,
    };
  });
}

export function buildPrologueMessageId(conversationId: string) {
  return `${PrologueMessageIdPrefix}${conversationId}`;
}
