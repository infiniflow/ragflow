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
import { submitInteraction } from '@/ee/services/chat-interaction';
import type { ChatTurn, IDialog, IMessage } from '@/interfaces/database/chat';
import {
  fetchSessionHistory,
  fetchTurn,
  interruptTurn,
  parseCompletionEventStream,
  requestChatCompletionStream,
} from '@/services/chat-completion-stream';
import chatService from '@/services/next-chat-service';
import { getAuthorization } from '@/utils/authorization-util';
import { buildMessageListWithUuid } from '@/utils/chat';
import { v4 as uuid } from 'uuid';
import { AnswerFlushIntervalMs } from './constants';
import { useChatStreamStore, type QueuedMessage } from './store';
import { TurnStream } from './turn';
import { mergeLocalFiles } from './utils';

export type RunChatCompletionStreamParams = Omit<QueuedMessage, 'sessionId'> & {
  conversationId: string;
};
const store = useChatStreamStore.getState;
const session = (id: string) => store().sessions[id];

// Auth is held outside the devtools-visible store. Never drain a previous
// user's queued question with the next user's credentials.
const owners = new WeakMap<object, string>();
function owns(id: string) {
  const entry = session(id);
  if (!entry) return false;
  if (entry.identity && owners.get(entry.identity) === getAuthorization())
    return true;
  store().removeSessions([id]);
  return false;
}

export function queueMessage(item: QueuedMessage) {
  const entry = session(item.sessionId);
  if (
    !entry ||
    !item.tenantId ||
    !item.configVersion ||
    !owns(item.sessionId) ||
    entry.ownerId !== item.userId ||
    entry.chatId !== item.chatId ||
    (entry.current && entry.current.tenantId !== item.tenantId) ||
    entry.messages.at(-1)?.queue_enabled === false ||
    entry.current?.clientMessageId === item.clientMessageId ||
    entry.queue?.some(
      (queued) => queued.clientMessageId === item.clientMessageId,
    )
  )
    return false;
  store().patchSession(item.sessionId, {
    queue: [...(entry.queue ?? []), item],
  });
  return true;
}

function findItem(id: string, key: string) {
  return session(id)?.queue?.find((x) => x.clientMessageId === key);
}
export function changeQueue(
  id: string,
  key: string,
  patch?: Partial<QueuedMessage>,
) {
  const entry = session(id);
  if (!entry?.queue) return;
  const queue = entry.queue.flatMap((x) => {
    if (x.clientMessageId !== key) return [x];
    return patch ? [{ ...x, ...patch }] : [];
  });
  const clearPriority =
    entry.priority === key &&
    (!patch || (patch.clientMessageId && patch.clientMessageId !== key));
  store().patchSession(id, {
    queue,
    priority: clearPriority ? undefined : entry.priority,
  });
  if (
    patch?.editing === false &&
    (entry.priority ?? entry.queue[0]?.clientMessageId) === key
  )
    void resumeAfterTurn(id, entry.messages.at(-1)?.turn_id);
}

function optimisticPair(messages: IMessage[], key: string) {
  const question = messages.at(-2);
  const answer = messages.at(-1);
  return (
    question?.role === MessageType.User &&
    question.awaitingServerId &&
    question.id === key &&
    answer?.role === MessageType.Assistant &&
    answer.id === key
  );
}

function appendDraft(item: QueuedMessage) {
  store().appendQuestion(item.sessionId, {
    role: MessageType.User,
    id: item.clientMessageId,
    conversationId: item.sessionId,
    content: item.question,
    files: item.files,
  });
}

export function discardDraft(item: QueuedMessage) {
  const { sessionId: id, clientMessageId: key } = item;
  if (!owns(id) || findItem(id, key) !== item) return;
  const { messages, isStreaming } = session(id);
  if (
    !isStreaming &&
    item.state === 'not_found' &&
    optimisticPair(messages, key)
  )
    store().patchSession(id, { messages: messages.slice(0, -2) });
  changeQueue(id, key);
}

export async function checkQueuedMessage(item: QueuedMessage) {
  const {
    chatId,
    sessionId: id,
    clientMessageId: key,
    operationId,
    targetTurnId,
  } = item;
  if (!owns(id)) return;
  if (item.state === 'not_found') {
    const { isStreaming, messages, dispatchBlocked } = session(id);
    if (isStreaming || dispatchBlocked || findItem(id, key) !== item) return;
    changeQueue(id, key);
    if (!optimisticPair(messages, key)) appendDraft(item);
    store().patchSession(id, { paused: false });
    await runChatCompletionStream({ ...item, conversationId: id });
    return;
  }
  try {
    const receipt = await fetchTurn(
      chatId,
      id,
      targetTurnId,
      targetTurnId ? undefined : key,
    );
    if (!owns(id) || findItem(id, key) !== item) return;
    if (operationId) {
      const status = receipt.operations?.[operationId];
      if (status === 'stopping' && targetTurnId) {
        await resumeInterruptedDraft(id, key, targetTurnId);
        return;
      }
      if (
        status === 'unknown' ||
        (!status && !receipt.released && receipt.creation !== 'deleted')
      )
        return;
      if (status === 'accepted') changeQueue(id, key);
      else
        changeQueue(id, key, {
          state: undefined,
          operationId: undefined,
          targetTurnId: undefined,
        });
      store().patchSession(id, { paused: true, priority: undefined });
      return;
    }
    if (receipt.creation === 'not_found') {
      changeQueue(id, key, { state: 'not_found' });
      return;
    }
    if (receipt.creation !== 'deleted' && !receipt.released) return;
    const messages = await fetchSessionHistory(chatId, id);
    if (!owns(id) || session(id).isStreaming || !findItem(id, key)) return;
    const idAliases =
      receipt.creation === 'created' && receipt.id
        ? { [receipt.id]: key }
        : undefined;
    changeQueue(id, key);
    store().patchSession(id, {
      messages: mergeLocalFiles(
        buildMessageListWithUuid(messages) as IMessage[],
        session(id)?.messages ?? [],
        idAliases,
      ),
      dispatchBlocked: receipt.creation !== 'deleted' && !receipt.saved,
      priority: undefined,
      paused: true,
    });
  } catch {
    changeQueue(id, key, { state: 'unknown' });
  }
}

function currentTurn(id: string) {
  const entry = session(id);
  if (!entry?.isStreaming) return;
  return entry.messages.at(-1);
}

export function immediateAction(
  item: QueuedMessage,
  turn?: ChatTurn,
  current?: QueuedMessage,
) {
  if (
    !turn?.turn_id ||
    !turn.attempt_id ||
    turn.phase !== 'running' ||
    item.state
  )
    return;
  if (
    turn.capabilities?.steer &&
    !item.files?.length &&
    current &&
    item.modelId === current.modelId &&
    item.enableThinking === current.enableThinking &&
    item.enableInternet === current.enableInternet &&
    item.configVersion === current.configVersion &&
    JSON.stringify(item.llmSetting) === JSON.stringify(current.llmSetting)
  )
    return 'steer';
  if (turn.capabilities?.interrupt) return 'interrupt';
}

export async function stopTurn(id: string) {
  const turn = currentTurn(id);
  const entry = session(id);
  if (!entry || !owns(id)) return;
  store().patchSession(id, { paused: true, priority: undefined });
  if (!turn?.capabilities?.interrupt || !turn.turn_id || !turn.attempt_id) {
    store().stopStream(id);
    return;
  }
  try {
    const receipt = await interruptTurn(
      entry.chatId,
      id,
      turn.turn_id,
      turn.attempt_id,
      uuid(),
    );
    if (receipt.status === 'stopping' || receipt.released) return;
  } catch {
    // Disconnect the same local request when the control route is unavailable.
  }
  if (session(id)?.abortController === entry.abortController)
    store().stopStream(id);
}

async function resumeInterruptedDraft(id: string, key: string, turnId: string) {
  changeQueue(id, key, {
    state: undefined,
    operationId: undefined,
    targetTurnId: undefined,
  });
  if (session(id).priority !== key) return;
  store().patchSession(id, { paused: false });
  if (!session(id).isStreaming) await resumeAfterTurn(id, turnId);
}

export async function sendNow(id: string, key: string) {
  const entry = session(id);
  const item = findItem(id, key);
  if (!entry || !item || item.state || item.editing || !owns(id)) return;
  if (!entry.isStreaming) {
    await drainQueue(id, key);
    return;
  }
  const turn = currentTurn(id);
  const action = immediateAction(item, turn, entry.current);
  if (!action || !turn?.turn_id || !turn.attempt_id || entry.priority) return;
  const operationId = uuid();
  store().patchSession(id, { paused: true, priority: key });
  changeQueue(id, key, {
    state: action === 'steer' ? 'steering' : 'waiting',
    operationId,
    targetTurnId: turn.turn_id,
  });
  let receipt: ChatTurn;
  try {
    receipt =
      action === 'steer'
        ? await submitInteraction(item.chatId, id, turn.turn_id, {
            operation_id: operationId,
            attempt_id: turn.attempt_id,
            text: item.question,
          })
        : await interruptTurn(
            item.chatId,
            id,
            turn.turn_id,
            turn.attempt_id,
            operationId,
          );
    if (
      action === 'interrupt' &&
      receipt.status === 'rejected' &&
      receipt.error_code === 'stale_attempt'
    ) {
      const latest = await fetchTurn(item.chatId, id, turn.turn_id).catch(
        () => undefined,
      );
      if (
        latest?.turn_id === turn.turn_id &&
        latest.attempt_id &&
        latest.attempt_id !== turn.attempt_id &&
        latest.phase === 'running' &&
        latest.capabilities?.interrupt &&
        owns(id) &&
        session(id).priority === key &&
        currentTurn(id)?.turn_id === turn.turn_id &&
        findItem(id, key)?.operationId === operationId
      ) {
        receipt = await interruptTurn(
          item.chatId,
          id,
          turn.turn_id,
          latest.attempt_id,
          operationId,
        );
      }
    }
  } catch {
    receipt = await fetchTurn(item.chatId, id, turn.turn_id).catch(
      () => ({}) as ChatTurn,
    );
    receipt.status = receipt.operations?.[operationId];
  }
  if (!owns(id) || findItem(id, key)?.operationId !== operationId) return;
  if (
    currentTurn(id) &&
    (currentTurn(id)?.turn_id !== turn.turn_id ||
      (action === 'steer' && currentTurn(id)?.attempt_id !== turn.attempt_id))
  ) {
    changeQueue(id, key, { state: 'unknown' });
    store().patchSession(id, { paused: true, priority: undefined });
    return;
  }
  if (!receipt.status || receipt.status === 'unknown') {
    changeQueue(id, key, { state: 'unknown' });
    return;
  }
  if (action === 'steer' && receipt.status === 'accepted') {
    const resume = session(id).priority === key;
    changeQueue(id, key);
    if (!resume) return;
    store().patchSession(id, { paused: false, priority: undefined });
    if (!session(id).isStreaming && successful(session(id).messages.at(-1)))
      await drainQueue(id);
    return;
  }
  if (
    action === 'interrupt' &&
    (receipt.status === 'stopping' ||
      (receipt.status === 'expired' && receipt.phase === 'completed'))
  ) {
    await resumeInterruptedDraft(id, key, turn.turn_id);
    return;
  }
  store().patchSession(id, { paused: true, priority: undefined });
  changeQueue(id, key, {
    state: 'rejected',
    operationId: undefined,
    targetTurnId: undefined,
  });
}

function successful(turn?: ChatTurn) {
  return (
    turn?.phase === 'completed' &&
    turn.queue_enabled !== false &&
    turn.saved &&
    turn.released &&
    !turn.incomplete
  );
}

async function resumeAfterTurn(id: string, turnId?: string) {
  const entry = session(id);
  const turn = entry?.messages.at(-1);
  if (
    !entry ||
    entry.isStreaming ||
    entry.paused ||
    !turn ||
    turn.queue_enabled === false ||
    turn.turn_id !== turnId ||
    !entry.queue?.length
  )
    return;
  if (
    successful(turn) ||
    (entry.priority &&
      turn.phase === 'interrupted' &&
      turn.saved &&
      turn.released &&
      !turn.incomplete)
  ) {
    await drainQueue(id, entry.priority);
  } else store().patchSession(id, { paused: true, priority: undefined });
}

async function drainQueue(id: string, key?: string) {
  const entry = session(id);
  const item = key ? findItem(id, key) : entry?.queue?.[0];
  if (
    !item ||
    entry.isStreaming ||
    entry.dispatchBlocked ||
    !owns(id) ||
    item.state ||
    item.editing ||
    entry.queue?.some(
      (x) =>
        x.state === 'sending' ||
        x.state === 'unknown' ||
        x.state === 'not_found',
    )
  )
    return;
  changeQueue(id, item.clientMessageId, { state: 'sending' });
  store().patchSession(id, { paused: false, priority: undefined });
  try {
    const response = await chatService.getChat(item.chatId);
    const chat: IDialog = response.data?.data;
    if (!owns(id) || !findItem(id, item.clientMessageId)) return;
    if (
      response.data?.code ||
      !chat?.tenant_id ||
      !chat.config_version ||
      !item.configVersion
    ) {
      changeQueue(id, item.clientMessageId, { state: undefined });
      store().patchSession(id, { paused: true });
      return;
    }
    if (chat.tenant_id !== item.tenantId) {
      store().removeSessions([id]);
      return;
    }
    if (
      chat.config_version !== item.configVersion ||
      chat.llm_id !== item.modelId
    ) {
      changeQueue(id, item.clientMessageId, {
        state: 'changed',
        replacement: {
          configVersion: chat.config_version,
          modelId: chat.llm_id,
          llmSetting: chat.llm_setting,
          datasets: chat.dataset_ids,
        },
      });
      store().patchSession(id, { paused: true });
      return;
    }
    if (
      session(id).isStreaming ||
      session(id).paused ||
      session(id).dispatchBlocked
    ) {
      changeQueue(id, item.clientMessageId, { state: undefined });
      return;
    }
    changeQueue(id, item.clientMessageId);
    appendDraft(item);
    await runChatCompletionStream({ ...item, conversationId: id });
  } catch {
    changeQueue(id, item.clientMessageId, { state: undefined });
    store().patchSession(id, { paused: true });
  }
}

async function settleChatTurn(
  item: QueuedMessage,
  turn: TurnStream,
  completed?: ChatTurn,
) {
  const { sessionId: id, chatId, refreshTitle, userId } = item;
  if (session(id)?.ownerId !== userId || !owns(id)) return;
  if (completed?.turn_id) {
    if (session(id).messages.at(-1)?.turn_id === completed.turn_id)
      store().patchSession(id, { prediction: { turnId: completed.turn_id } });
    if (completed.title_pending) refreshTitle(chatId);
  }
  if (turn.canAdvance) await resumeAfterTurn(id, turn.turnId);
}

function canRestoreHistory(receipt: ChatTurn, turnId?: string) {
  return (
    receipt.creation === 'deleted' ||
    (receipt.creation === 'created' &&
      receipt.released &&
      (!turnId || receipt.turn_id === turnId))
  );
}

async function reconcile(
  item: QueuedMessage,
  controller: AbortController,
  turnId?: string,
) {
  const { sessionId: id, chatId, clientMessageId } = item;
  const active = () => session(id)?.abortController === controller && owns(id);
  const receipt = await fetchTurn(chatId, id, undefined, clientMessageId).catch(
    () => ({ creation: 'unknown' }) as ChatTurn,
  );
  if (!active()) return;
  if (canRestoreHistory(receipt, turnId)) {
    const messages = await fetchSessionHistory(chatId, id).catch(
      () => undefined,
    );
    if (messages && active()) {
      const created = receipt.creation === 'created';
      const idAliases =
        created && receipt.id ? { [receipt.id]: clientMessageId } : undefined;
      store().patchSession(id, {
        messages: mergeLocalFiles(
          buildMessageListWithUuid(messages) as IMessage[],
          session(id).messages,
          idAliases,
        ),
        paused: true,
        priority: undefined,
        dispatchBlocked: created && !receipt.saved,
      });
      if (!created || !receipt.saved) return;
      return receipt.phase === 'completed' ? receipt : undefined;
    }
  }
  if (!active()) return;
  store().patchSession(id, {
    paused: true,
    priority: undefined,
    queue: [
      {
        ...item,
        state: receipt.creation === 'not_found' ? 'not_found' : 'unknown',
      },
      ...(session(id).queue ?? []),
    ],
  });
}

export async function runChatCompletionStream({
  conversationId: id,
  ...params
}: RunChatCompletionStreamParams) {
  const controller = new AbortController();
  const item: QueuedMessage = { ...params, sessionId: id };
  if (!item.userId || !store().beginStream(id, controller, item))
    return { ok: false, aborted: false };
  const identity = {};
  owners.set(identity, getAuthorization());
  store().patchSession(id, {
    identity,
    ownerId: item.userId,
    chatId: item.chatId,
  });
  const active = () => session(id)?.abortController === controller && owns(id);
  const turn = new TurnStream();
  let timer: ReturnType<typeof setTimeout> | undefined;
  let dirty = false;
  let lastFlush = 0;
  let rejected = false;
  let rejection: QueuedMessage['state'] = 'rejected';
  let duplicate = false;
  let deleted = false;
  let settledHere = false;
  let completed: ChatTurn | undefined;
  const flush = () => {
    clearTimeout(timer);
    timer = undefined;
    if (!dirty || !active()) return;
    dirty = false;
    store().applyAnswer(id, turn.snapshot(), controller);
    lastFlush = Date.now();
  };
  const failDenied = (message: string) => {
    turn.push({
      id: item.clientMessageId,
      answer: `403: ${message}`,
      phase: 'failed',
      final: true,
    });
    dirty = true;
    if (active()) store().patchSession(id, { paused: true });
  };
  try {
    const response = await requestChatCompletionStream(item, controller.signal);
    if (
      !response.ok ||
      response.headers.get('Content-Type')?.includes('application/json')
    ) {
      const payload = await response.json();
      if (response.status === 403 || payload?.code === 403) {
        failDenied(payload?.message || response.statusText);
      } else {
        rejected = payload?.data?.creation === 'rejected';
      }
      if (payload?.data?.error_code === 'attachment_unavailable')
        rejection = 'attachment_unavailable';
    } else {
      for await (const frame of parseCompletionEventStream(response)) {
        if (!active() || controller.signal.aborted) break;
        if (frame.session_id && frame.session_id !== id) continue;
        if (frame.creation === 'deleted') {
          if (turn.turnId && frame.turn_id !== turn.turnId) continue;
          deleted = true;
          break;
        }
        if (frame.code === 403) {
          failDenied(frame.message || frame.answer || 'Forbidden');
          break;
        }
        if (frame.creation === 'rejected') {
          if (frame.error_code === 'attachment_unavailable')
            rejection = 'attachment_unavailable';
          rejected = true;
          break;
        }
        if (frame.duplicate || frame.creation === 'unknown') {
          duplicate = true;
          break;
        }
        if (!turn.push(frame)) continue;
        dirty = true;
        const delay = AnswerFlushIntervalMs - (Date.now() - lastFlush);
        if (
          delay <= 0 ||
          frame.final ||
          frame.interaction ||
          frame.phase ||
          frame.error_code
        )
          flush();
        else timer ??= setTimeout(flush, delay);
        if (turn.finished) {
          if (turn.persisted && turn.phase === 'completed') completed = frame;
          if (turn.native && active())
            store().patchSession(id, {
              dispatchBlocked:
                !frame.saved ||
                !frame.released ||
                frame.queue_enabled === false,
            });
          break;
        }
      }
    }
  } catch {
    // The creation receipt distinguishes an unsubmitted draft from a lost reply.
  } finally {
    flush();
    try {
      if (active() && (deleted || rejected)) {
        const entry = session(id);
        store().patchSession(id, {
          paused: true,
          messages: entry.messages.slice(0, -2),
          ...(deleted
            ? { priority: undefined }
            : {
                queue: [{ ...item, state: rejection }, ...(entry.queue ?? [])],
              }),
        });
      } else if (active() && (duplicate || turn.incomplete || !turn.finished)) {
        completed = await reconcile(item, controller, turn.turnId);
      }
    } finally {
      settledHere = active();
      store().endStream(id, controller);
    }
  }
  if (settledHere && !controller.signal.aborted)
    await settleChatTurn(item, turn, completed);
  return {
    ok:
      deleted ||
      !!completed ||
      (!rejected &&
        !duplicate &&
        !turn.incomplete &&
        turn.finished &&
        turn.phase !== 'failed'),
    aborted: controller.signal.aborted,
  };
}
