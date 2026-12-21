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
import { buildMessageUuidWithRole } from '@/utils/chat';
import { useChatStreamStore } from '../store';
import { mergeLocalFiles } from '../utils';

describe('chat stream stable clientKey', () => {
  beforeEach(() => {
    useChatStreamStore.setState({ sessions: {} });
  });

  it('keeps virtualizer item keys stable when server assigns answer.id on first SSE frame', () => {
    const store = useChatStreamStore.getState();
    const sessionId = 'session-1';
    store.ensureSession(sessionId, 'chat-1');
    store.appendQuestion(sessionId, {
      id: 'client-uuid-1',
      role: MessageType.User,
      content: 'Find LB99',
      conversationId: sessionId,
    });

    const before = useChatStreamStore.getState().sessions[sessionId].messages;
    const beforeKeys = before.map((m) => buildMessageUuidWithRole(m));
    expect(beforeKeys).toEqual([
      'user_client-uuid-1',
      'assistant_client-uuid-1',
    ]);

    const controller = new AbortController();
    store.beginStream(sessionId, controller);
    store.applyAnswer(
      sessionId,
      {
        id: 'server-turn-id-99',
        answer: 'Searching...',
      },
      controller,
    );

    const after = useChatStreamStore.getState().sessions[sessionId].messages;
    expect(after.map((m) => m.id)).toEqual([
      'server-turn-id-99',
      'server-turn-id-99',
    ]);
    expect(after.map((m) => buildMessageUuidWithRole(m))).toEqual(beforeKeys);

    store.endStream(sessionId, controller);

    // Server refresh after stream end preserves clientKey too.
    store.hydrateFromServer(sessionId, [
      { id: 'server-turn-id-99', role: MessageType.User, content: 'Find LB99' },
      {
        id: 'server-turn-id-99',
        role: MessageType.Assistant,
        content: 'Final answer',
      },
    ]);

    const hydrated = useChatStreamStore.getState().sessions[sessionId].messages;
    expect(hydrated.map((m) => buildMessageUuidWithRole(m))).toEqual(
      beforeKeys,
    );
  });

  it('preserves optimistic clientKey via receipt idAliases and respects omitted has_turn_view', () => {
    const local = [
      {
        id: 'client-msg-1',
        clientKey: 'ck-1',
        role: MessageType.User,
        content: 'Question',
      },
      {
        id: 'client-msg-1',
        clientKey: 'ck-1',
        role: MessageType.Assistant,
        content: '',
        turn_view: {
          version: 1 as const,
          turn_id: 'turn-1',
          phase: 'completed' as const,
          blocks: [
            {
              block_id: 'b1',
              attempt_id: 'a1',
              kind: 'reasoning' as const,
              text: 'Hidden when operator disables views',
            },
          ],
        },
      },
    ];

    // Server omits has_turn_view (views disabled): local.turn_view must NOT be copied back,
    // while clientKey is preserved across the receipt id alias.
    const mergedWithoutView = mergeLocalFiles(
      [
        {
          id: 'server-msg-99',
          role: MessageType.User,
          content: 'Question',
        },
        {
          id: 'server-msg-99',
          role: MessageType.Assistant,
          content: 'Answer',
        },
      ],
      local,
      { 'server-msg-99': 'client-msg-1' },
    );

    expect(mergedWithoutView.map((m) => m.clientKey)).toEqual(['ck-1', 'ck-1']);
    expect(mergedWithoutView[1].turn_view).toBeUndefined();

    // When server confirms has_turn_view: true, local.turn_view is reused as cache.
    const mergedWithView = mergeLocalFiles(
      [
        {
          id: 'server-msg-99',
          role: MessageType.Assistant,
          content: 'Answer',
          has_turn_view: true,
        },
      ],
      local,
      { 'server-msg-99': 'client-msg-1' },
    );
    expect(mergedWithView[0].turn_view?.blocks).toHaveLength(1);
  });

  it('skips restoring a sole reasoning block that duplicates the final answer', () => {
    const store = useChatStreamStore.getState();
    const controller = new AbortController();
    store.ensureSession('session-dup', 'chat-1');
    store.appendQuestion('session-dup', {
      id: 'm1',
      role: MessageType.User,
      content: 'Hi',
      conversationId: 'session-dup',
    });
    store.beginStream('session-dup', controller);

    store.applyAnswer(
      'session-dup',
      {
        id: 'm1',
        answer: '',
        turn_id: 'turn-dup',
        phase: 'running',
        turn_view: {
          version: 1,
          turn_id: 'turn-dup',
          phase: 'running',
          blocks: [
            {
              block_id: 'r1',
              attempt_id: 'a1',
              kind: 'reasoning',
              text: 'Exact same final answer',
            },
          ],
        },
      },
      controller,
    );

    store.applyAnswer(
      'session-dup',
      {
        id: 'm1',
        answer: 'Exact same final answer',
        turn_id: 'turn-dup',
        phase: 'completed',
        turn_view: {
          version: 1,
          turn_id: 'turn-dup',
          phase: 'completed',
          blocks: [],
        },
      },
      controller,
    );
    store.endStream('session-dup', controller);

    const saved = useChatStreamStore
      .getState()
      .sessions['session-dup']?.messages.at(-1);
    expect(saved?.turn_view?.blocks).toEqual([]);
  });
});
