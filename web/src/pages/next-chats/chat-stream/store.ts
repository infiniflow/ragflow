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

/**
 * Module-level store for the single-chat SSE stream.
 *
 * The message list, the streaming flag and the AbortController live here rather
 * than in component state so an in-flight stream survives unmounting
 * `/chat/:id`. The reader loop (see run-stream.ts) writes straight into this
 * store, so navigating away and back re-subscribes to a stream that never
 * stopped.
 */
import { IAnswer, IMessage } from '@/interfaces/database/chat';
import type { ChatCompletionStreamParams } from '@/services/chat-completion-stream';
import { MessageType } from '@/constants/chat';
import { create } from 'zustand';
import { devtools } from 'zustand/middleware';
import { MaxCachedChatSessions, EnableChatStreamDevtools } from './constants';
import {
  buildAssistantMessageFromAnswer,
  buildPrologueMessageId,
  buildQuestionAndPlaceholder,
  clearTurnStartTime,
  mergeLocalFiles,
} from './utils';

export type QueuedMessage = ChatCompletionStreamParams & {
  refreshTitle: (chatId: string) => void;
  clientMessageId: string;
  chatId: string;
  userId: string;
  tenantId: string;
  modelId: string;
  datasets: string[];
  replacement?: Pick<
    QueuedMessage,
    'configVersion' | 'modelId' | 'llmSetting' | 'datasets'
  >;
  state?:
    | 'unknown'
    | 'not_found'
    | 'changed'
    | 'sending'
    | 'rejected'
    | 'attachment_unavailable'
    | 'waiting'
    | 'steering';
  operationId?: string;
  targetTurnId?: string;
  editing?: boolean;
};

export type ChatStreamSession = {
  prediction?: { turnId: string; text?: string };
  queue?: QueuedMessage[];
  paused?: boolean;
  dispatchBlocked?: boolean;
  ownerId?: string;
  identity?: object;
  current?: QueuedMessage;
  lastOptions?: Pick<QueuedMessage, 'enableThinking' | 'enableInternet'>;
  priority?: string;
  expanded?: Record<string, boolean>;
  chatId: string;
  messages: IMessage[];
  isStreaming: boolean;
  abortController?: AbortController;
  lastActiveAt: number;
};

export type ChatStreamState = {
  sessions: Record<string, ChatStreamSession>;
  patchSession(conversationId: string, patch: Partial<ChatStreamSession>): void;

  ensureSession(conversationId: string, chatId: string): void;
  seedPrologue(conversationId: string, chatId: string, prologue: string): void;
  hydrateFromServer(conversationId: string, messages: IMessage[]): void;
  appendQuestion(conversationId: string, message: IMessage): void;
  beginStream(
    conversationId: string,
    controller: AbortController,
    current?: QueuedMessage,
  ): boolean;
  applyAnswer(
    conversationId: string,
    answer: IAnswer,
    controller?: AbortController,
  ): void;
  removeMessageById(conversationId: string, messageId: string): void;
  endStream(conversationId: string, controller?: AbortController): void;
  stopStream(conversationId: string): void;
  removeSessions(conversationIds: string[]): void;
};

function createSession(chatId: string): ChatStreamSession {
  return {
    chatId,
    messages: [],
    isStreaming: false,
    lastActiveAt: Date.now(),
  };
}

/**
 * Drops the least recently used idle sessions once the cache exceeds
 * MaxCachedChatSessions. Never evicts a streaming session or the session being
 * acted on. Only called from actions that can create a new entry — never from
 * the per-chunk hot path.
 */
function evictIdleSessions(
  sessions: Record<string, ChatStreamSession>,
  protectedId: string,
): Record<string, ChatStreamSession> {
  const ids = Object.keys(sessions);
  if (ids.length <= MaxCachedChatSessions) return sessions;

  const evictable = ids
    .filter(
      (id) =>
        id !== protectedId &&
        !sessions[id].isStreaming &&
        !sessions[id].queue?.length,
    )
    .sort((a, b) => sessions[a].lastActiveAt - sessions[b].lastActiveAt);

  const removeCount = ids.length - MaxCachedChatSessions;
  const next = { ...sessions };
  evictable.slice(0, removeCount).forEach((id) => {
    delete next[id];
  });
  return next;
}

function predictionForMessages(
  prediction: ChatStreamSession['prediction'],
  messages: IMessage[],
) {
  return prediction?.turnId === messages.at(-1)?.turn_id
    ? prediction
    : undefined;
}

export const useChatStreamStore = create<ChatStreamState>()(
  devtools(
    (set, get) => ({
      sessions: {},

      patchSession: (id, patch) =>
        set((state) => {
          const previous = state.sessions[id];
          if (!previous) return state;
          return {
            sessions: { ...state.sessions, [id]: { ...previous, ...patch } },
          };
        }),

      ensureSession: (conversationId, chatId) => {
        if (!conversationId) return;
        if (get().sessions[conversationId]) return;
        set(
          (state) => ({
            sessions: evictIdleSessions(
              {
                ...state.sessions,
                [conversationId]: createSession(chatId),
              },
              conversationId,
            ),
          }),
          false,
          'ensureSession',
        );
      },

      seedPrologue: (conversationId, chatId, prologue) => {
        if (!conversationId) return;
        const session = get().sessions[conversationId];
        // Idempotent: a session that already holds messages (a seeded prologue
        // under StrictMode's double effect, or a real exchange) is left alone.
        if (session && session.messages.length > 0) return;

        const prologueMessage: IMessage = {
          role: MessageType.Assistant,
          content: prologue,
          id: buildPrologueMessageId(conversationId),
          conversationId,
        };

        set(
          (state) => ({
            sessions: evictIdleSessions(
              {
                ...state.sessions,
                [conversationId]: {
                  ...(state.sessions[conversationId] ?? createSession(chatId)),
                  messages: [prologueMessage],
                  lastActiveAt: Date.now(),
                },
              },
              conversationId,
            ),
          }),
          false,
          'seedPrologue',
        );
      },

      hydrateFromServer: (conversationId, messages) => {
        if (!conversationId) return;
        const session = get().sessions[conversationId];
        // A stream in flight owns the list: the answer it is building hasn't
        // been persisted yet, so anything the server returns is behind.
        if (session?.isStreaming) return;
        // Otherwise compare lengths instead of latching authority to the local
        // list forever. A shorter server list is a stale snapshot taken before
        // the latest exchange was persisted — accepting it would truncate a
        // just-finished answer (the pre-existing race). An equal or longer list
        // is at least as new as what we hold, and it carries the real message
        // ids, references and prompts that the SSE payload lacks, plus any
        // exchange added from another tab.
        if (session && messages.length < session.messages.length) return;

        set(
          (state) => {
            const previous = state.sessions[conversationId];
            return {
              sessions: evictIdleSessions(
                {
                  ...state.sessions,
                  [conversationId]: {
                    ...(previous ?? createSession('')),
                    prediction: predictionForMessages(
                      previous?.prediction,
                      messages,
                    ),
                    messages: mergeLocalFiles(
                      messages,
                      previous?.messages ?? [],
                    ),
                    lastActiveAt: Date.now(),
                  },
                },
                conversationId,
              ),
            };
          },
          false,
          'hydrateFromServer',
        );
      },

      appendQuestion: (conversationId, message) => {
        if (!conversationId) return;
        set(
          (state) => {
            const previous =
              state.sessions[conversationId] ?? createSession('');
            return {
              sessions: evictIdleSessions(
                {
                  ...state.sessions,
                  [conversationId]: {
                    ...previous,
                    prediction: undefined,
                    messages: [
                      ...previous.messages,
                      ...buildQuestionAndPlaceholder(message),
                    ],
                    lastActiveAt: Date.now(),
                  },
                },
                conversationId,
              ),
            };
          },
          false,
          'appendQuestion',
        );
      },

      beginStream: (conversationId, controller, current) => {
        if (!conversationId) return false;
        // Guard against a duplicate start (StrictMode, double submit).
        if (get().sessions[conversationId]?.isStreaming) return false;

        // Clear any stale timer baseline before a fresh or retried stream
        // begins (e.g. a not_found retry reusing the same optimistic clientKey).
        const trailingAssistant =
          get().sessions[conversationId]?.messages.at(-1);
        clearTurnStartTime(
          trailingAssistant?.clientKey,
          trailingAssistant?.turn_id,
          trailingAssistant?.id,
          current?.clientMessageId,
        );

        set(
          (state) => {
            const previous =
              state.sessions[conversationId] ?? createSession('');
            return {
              sessions: {
                ...state.sessions,
                [conversationId]: {
                  ...previous,
                  prediction: undefined,
                  isStreaming: true,
                  dispatchBlocked: false,
                  paused: previous.queue?.length ? previous.paused : false,
                  abortController: controller,
                  current,
                  lastOptions: {
                    enableThinking: current?.enableThinking,
                    enableInternet: current?.enableInternet,
                  },
                  lastActiveAt: Date.now(),
                },
              },
            };
          },
          false,
          'beginStream',
        );
        return true;
      },

      applyAnswer: (conversationId, answer, controller) => {
        if (!conversationId) return;
        set(
          (state) => {
            const previous = state.sessions[conversationId];
            if (!previous) return state;
            // A session that is no longer streaming has no trailing placeholder
            // to fill in. The reader's final flush runs before endStream, so
            // this also guards the case where the in-flight question (and its
            // placeholder) were just deleted: without it, the flush would slice
            // off whatever message is now last.
            if (
              !previous.isStreaming ||
              (controller && controller !== previous.abortController)
            )
              return state;
            const previousAssistant = previous.messages.at(-1);
            const messages = previous.messages.slice(0, -1);
            const question = messages.at(-1);
            // The server assigns the turn ID for question-only requests.
            // Keep the local question and streamed answer paired under that ID
            // while preserving their original clientKey for virtualizer stability.
            if (
              answer.id &&
              question?.role === MessageType.User &&
              (question.id !== answer.id || question.awaitingServerId)
            ) {
              messages[messages.length - 1] = {
                ...question,
                id: answer.id,
                awaitingServerId: false,
              };
            }
            const nextAssistant = buildAssistantMessageFromAnswer(
              answer,
              previousAssistant?.clientKey,
            );
            // If the live stream rendered genuine reasoning/process blocks and
            // the terminal frame pruned them to an empty array, keep the
            // non-duplicate streamed blocks so the process panel folds shut
            // consistently instead of disappearing — while skipping a sole
            // reasoning block whose text merely duplicates the final answer.
            if (
              previousAssistant?.turn_view?.blocks?.length &&
              nextAssistant.turn_view &&
              nextAssistant.turn_view.blocks.length === 0 &&
              nextAssistant.turn_view.turn_id ===
                previousAssistant.turn_view.turn_id
            ) {
              const finalAnswerText = nextAssistant.content?.trim() ?? '';
              const nonDuplicateBlocks =
                previousAssistant.turn_view.blocks.filter(
                  (block) =>
                    !(
                      block.kind === 'reasoning' &&
                      finalAnswerText.length > 0 &&
                      block.text?.trim() === finalAnswerText
                    ),
                );
              if (nonDuplicateBlocks.length > 0) {
                nextAssistant.turn_view = {
                  ...nextAssistant.turn_view,
                  blocks: nonDuplicateBlocks.map((block) =>
                    block.status === 'running'
                      ? { ...block, status: 'interrupted' }
                      : block,
                  ),
                };
              }
            }
            messages.push(nextAssistant);
            return {
              sessions: {
                ...state.sessions,
                [conversationId]: {
                  ...previous,
                  messages,
                  lastActiveAt: Date.now(),
                },
              },
            };
          },
          false,
          'applyAnswer',
        );
      },

      removeMessageById: (conversationId, messageId) => {
        if (!conversationId) return;

        // Deleting the question that is currently being answered has to stop
        // that answer too: the stream lives at module level, so it would
        // otherwise keep producing tokens for a question that is gone. The
        // question and its assistant placeholder are appended as a pair (and
        // share an id), so the in-flight question sits second to last.
        const session = get().sessions[conversationId];
        const removingStreamedQuestion = Boolean(
          session?.isStreaming && session.messages.at(-2)?.id === messageId,
        );
        if (removingStreamedQuestion) {
          session?.abortController?.abort();
        }
        const removed = session?.messages.filter((x) => x.id === messageId);
        removed?.forEach((msg) =>
          clearTurnStartTime(msg.clientKey, msg.turn_id, msg.id),
        );

        set(
          (state) => {
            const previous = state.sessions[conversationId];
            if (!previous) return state;
            const messages = previous.messages.filter(
              (x) => x.id !== messageId,
            );
            return {
              sessions: {
                ...state.sessions,
                [conversationId]: {
                  ...previous,
                  messages,
                  prediction: predictionForMessages(
                    previous.prediction,
                    messages,
                  ),
                  // Close the session right here instead of waiting for the
                  // reader's endStream, so the abort's trailing flush can't
                  // write the deleted answer back into the list.
                  ...(removingStreamedQuestion && {
                    isStreaming: false,
                    abortController: undefined,
                    current: undefined,
                    priority: undefined,
                    paused: true,
                  }),
                },
              },
            };
          },
          false,
          'removeMessageById',
        );
      },

      endStream: (conversationId, controller) => {
        if (!conversationId) return;
        const currentSession = get().sessions[conversationId];
        if (
          currentSession &&
          (!controller || currentSession.abortController === controller)
        ) {
          const lastMsg = currentSession.messages.at(-1);
          clearTurnStartTime(
            lastMsg?.clientKey,
            lastMsg?.turn_id,
            lastMsg?.id,
            currentSession.current?.clientMessageId,
          );
        }
        set(
          (state) => {
            const previous = state.sessions[conversationId];
            if (
              !previous ||
              (controller && previous.abortController !== controller)
            )
              return state;
            return {
              sessions: {
                ...state.sessions,
                [conversationId]: {
                  ...previous,
                  isStreaming: false,
                  abortController: undefined,
                  current: undefined,
                },
              },
            };
          },
          false,
          'endStream',
        );
      },

      stopStream: (conversationId) => {
        if (!conversationId) return;
        get().patchSession(conversationId, {
          paused: true,
          priority: undefined,
        });
        get().sessions[conversationId]?.abortController?.abort();
      },

      removeSessions: (conversationIds) => {
        if (conversationIds.length === 0) return;
        set(
          (state) => {
            const sessions = { ...state.sessions };
            conversationIds.forEach((id) => {
              sessions[id]?.abortController?.abort();
              delete sessions[id];
            });
            return { sessions };
          },
          false,
          'removeSessions',
        );
      },
    }),
    { name: 'chat-stream', enabled: EnableChatStreamDevtools },
  ),
);

// Shared empty array so a session-less selector keeps returning the same
// reference and doesn't trigger re-renders.
const EmptyMessages: IMessage[] = [];

export function useChatStreamMessages(conversationId: string) {
  return useChatStreamStore(
    (state) => state.sessions[conversationId]?.messages ?? EmptyMessages,
  );
}

export function useIsChatStreaming(conversationId: string) {
  return useChatStreamStore(
    (state) => state.sessions[conversationId]?.isStreaming ?? false,
  );
}
