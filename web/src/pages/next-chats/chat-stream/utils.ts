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

import { MessageType } from '@/constants/chat';
import { IAnswer, IMessage } from '@/interfaces/database/chat';
import { buildMessageUuid } from '@/utils/chat';
import { omit } from 'lodash';
import { PrologueMessageIdPrefix } from './constants';

/** Builds the assistant message that replaces the trailing placeholder. */
export function buildAssistantMessageFromAnswer(
  answer: IAnswer,
  clientKey?: string,
): IMessage {
  const id = buildMessageUuid({ id: answer.id, role: MessageType.Assistant });
  return {
    role: MessageType.Assistant,
    content: answer.answer,
    reference: answer.reference,
    id,
    prompt: answer.prompt,
    audio_binary: answer.audio_binary,
    ...omit(answer, 'reference'),
    ...(clientKey ? { clientKey } : {}),
  } as IMessage;
}

/**
 * Builds the user question plus the empty assistant placeholder that the
 * streamed answer will progressively fill in.
 */
export function buildQuestionAndPlaceholder(message: IMessage): IMessage[] {
  const id = buildMessageUuid(message);
  const clientKey = message.clientKey ?? id;
  return [
    {
      ...message,
      id,
      clientKey,
      awaitingServerId: true,
    },
    {
      role: MessageType.Assistant,
      content: '',
      conversationId: message.conversationId,
      id,
      clientKey,
    } as IMessage,
  ];
}

/**
 * Server messages don't carry the locally uploaded `File` instances or the
 * local `clientKey` assigned before the server issued a turn ID. Re-attach
 * both so attachments and virtualizer keys survive a server refresh.
 *
 * When a receipt is the first source of the server message ID (e.g. stream
 * dropped before the first SSE frame), `idAliases` maps that server message ID
 * back to the optimistic pair's `clientMessageId` so its keys stay stable.
 *
 * Never restore `local.turn_view` when the server omitted `has_turn_view`:
 * `ChatSessionService` omits `has_turn_view` when an operator disables turn
 * views, so only reuse `local.turn_view` as an in-memory cache when the server
 * confirms `has_turn_view` is enabled.
 */
export function mergeLocalFiles(
  serverMessages: IMessage[],
  localMessages: IMessage[],
  idAliases?: Record<string, string>,
): IMessage[] {
  const localByRoleId = new Map(
    localMessages.map((x) => [`${x.role}_${x.id}`, x] as const),
  );

  if (localByRoleId.size === 0) {
    return serverMessages;
  }

  return serverMessages.map((x) => {
    const aliasId = idAliases?.[x.id];
    const local =
      localByRoleId.get(`${x.role}_${x.id}`) ??
      (aliasId ? localByRoleId.get(`${x.role}_${aliasId}`) : undefined);
    if (!local) return x;
    return {
      ...x,
      ...(local.clientKey ? { clientKey: local.clientKey } : {}),
      ...(local.files?.length ? { files: local.files } : {}),
      ...(!x.turn_view && x.has_turn_view && local.turn_view?.blocks?.length
        ? { turn_view: local.turn_view }
        : {}),
    };
  });
}

export const ToolLabelKeys: Record<string, string> = {
  search_semantic_chunks: 'chat.turn.toolSemanticSearch',
  search_bm25_chunks: 'chat.turn.toolKeywordSearch',
  grep_chunks: 'chat.turn.toolGrepChunks',
  list_chunks: 'chat.turn.toolListChunks',
  web_search: 'chat.turn.toolWebSearch',
};

const LiveTurnPhases = new Set([
  'starting',
  'running',
  'waiting_input',
  'stopping',
]);

export function isLiveTurnPhase(phase?: string): boolean {
  return Boolean(phase) && LiveTurnPhases.has(phase as string);
}

export function buildPrologueMessageId(conversationId: string) {
  return `${PrologueMessageIdPrefix}${conversationId}`;
}

// Preserve live timer start baselines outside virtualized rows so scrolling
// away from a running reply and returning does not restart the clock at 0.0s,
// while clearing them explicitly from the stream request lifecycle.
const MaxTrackedTurnStarts = 64;
const turnStartTimes = new Map<string, number>();

export function getOrSeedTurnStart(
  turnKey: string,
  serverElapsedMs: number,
): number {
  const now = Date.now();
  const existing = turnStartTimes.get(turnKey);
  if (existing !== undefined) {
    const adjusted = Math.min(existing, now - serverElapsedMs);
    turnStartTimes.set(turnKey, adjusted);
    return adjusted;
  }
  if (turnStartTimes.size >= MaxTrackedTurnStarts) {
    const oldestKey = turnStartTimes.keys().next().value;
    if (oldestKey !== undefined) {
      turnStartTimes.delete(oldestKey);
    }
  }
  const seeded = now - serverElapsedMs;
  turnStartTimes.set(turnKey, seeded);
  return seeded;
}

export function setTurnStartTime(turnKey: string, startedAt: number): void {
  turnStartTimes.set(turnKey, startedAt);
}

export function clearTurnStartTime(
  ...turnKeys: Array<string | undefined>
): void {
  for (const key of turnKeys) {
    if (key) {
      turnStartTimes.delete(key);
    }
  }
}
