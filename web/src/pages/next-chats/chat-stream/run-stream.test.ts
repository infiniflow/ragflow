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
import {
  changeQueue,
  checkQueuedMessage,
  discardDraft,
  queueMessage,
  runChatCompletionStream,
  sendNow,
  stopTurn,
} from './run-stream';
import { useChatStreamStore } from './store';
import frames from './turn.fixture.json';
import outcomes from './turn-results.fixture.json';

const mockRequest = jest.fn();
const mockLookup = jest.fn();
const mockHistory = jest.fn();
const mockGetChat = jest.fn();
const mockInterrupt = jest.fn();
let mockIdentity = 'owner';
jest.mock('@/utils/chat', () => ({
  buildMessageUuid: ({ id }: { id: string }) => id,
  buildMessageListWithUuid: (messages: unknown) => messages,
}));
jest.mock('@/utils/authorization-util', () => ({
  getAuthorization: () => mockIdentity,
}));
jest.mock('@/services/next-chat-service', () => ({
  getChat: (...args: unknown[]) => mockGetChat(...args),
}));
jest.mock('@/ee/services/chat-interaction', () => ({
  submitInteraction: jest.fn(),
}));
jest.mock('@/services/chat-completion-stream', () => ({
  requestChatCompletionStream: (...args: unknown[]) => mockRequest(...args),
  fetchTurn: (...args: unknown[]) => mockLookup(...args),
  fetchSessionHistory: () => mockHistory(),
  interruptTurn: (...args: unknown[]) => mockInterrupt(...args),
  parseCompletionEventStream: ({ body }: { body: unknown }) => body,
}));

const fixture = {
  sessionId: 's',
  chatId: 'c',
  refreshTitle: jest.fn(),
  modelId: 'm',
  userId: 'u',
  tenantId: 't',
  datasets: [],
  configVersion: 'v1',
  enableThinking: '0',
  clientMessageId: 'first',
  question: 'first',
};
const response = (body: unknown) => ({
  body,
  ok: true,
  headers: new Headers(),
});
const state = useChatStreamStore.getState;
const session = () => state().sessions.s;
const send = () => runChatCompletionStream({ ...fixture, conversationId: 's' });
const enqueue = (key: string) =>
  queueMessage({
    ...fixture,
    clientMessageId: key,
    question: key,
    enableThinking: '5',
  });

beforeEach(() => {
  jest.resetAllMocks();
  mockHistory.mockResolvedValue([{ role: 'user', content: 'first', id: 'q1' }]);
  mockIdentity = 'owner';
  useChatStreamStore.setState({ sessions: {} });
  state().ensureSession('s', 'c');
  state().appendQuestion('s', {
    role: MessageType.User,
    id: 'first',
    content: 'first',
  });
  mockGetChat.mockResolvedValue({
    data: { data: { tenant_id: 't', llm_id: 'm', config_version: 'v1' } },
  });
  mockRequest.mockResolvedValue(response(frames));
});

const titleResponse = (saved = true) =>
  response([
    ...frames.slice(0, -1),
    { ...frames.at(-1), saved, title_pending: true },
  ]);

test('only a saved completed turn can offer a draft and schedule a title refresh', async () => {
  mockRequest.mockResolvedValueOnce(titleResponse());
  await send();
  expect(fixture.refreshTitle).toHaveBeenCalledWith('c');
  expect(session().prediction).toEqual({ turnId: 't1' });
  mockRequest.mockResolvedValueOnce(titleResponse(false));
  await send();
  expect(fixture.refreshTitle).toHaveBeenCalledTimes(1);
  expect(session().prediction).toBeUndefined();
});

const nextTurn = (turnId: string) =>
  frames.map((f) => ({
    ...f,
    turn_id: turnId,
    id: f.id ? 'q2' : undefined,
    turn_view: f.turn_view && { ...f.turn_view, turn_id: turnId },
  }));
test('only the last queued reply owns the prediction', async () => {
  mockRequest
    .mockResolvedValueOnce(response(frames))
    .mockResolvedValueOnce(response(nextTurn('t2')));
  const run = send();
  expect(enqueue('second')).toBe(true);
  await run;
  expect(mockRequest).toHaveBeenCalledTimes(2);
  expect(session().prediction?.turnId).toBe('t2');
});

test('a regenerated answer gets a new prediction and deleting it removes the draft', async () => {
  await send();
  state().appendQuestion('s', {
    id: 'again',
    role: MessageType.User,
    content: 'first',
  });
  expect(session().prediction).toBeUndefined();
  mockRequest.mockResolvedValueOnce(response(nextTurn('regen')));
  await runChatCompletionStream({
    ...fixture,
    conversationId: 's',
    clientMessageId: 'again',
  });
  expect(session().prediction?.turnId).toBe('regen');
  state().removeMessageById('s', 'q2');
  expect(session().prediction).toBeUndefined();
});

test('sends 8 → 0 → 5 exactly once and ignores late errors after final', async () => {
  state().patchSession('s', { paused: true });
  mockRequest.mockResolvedValueOnce(
    response([...frames, { creation: 'rejected' }]),
  );
  const run = runChatCompletionStream({
    ...fixture,
    conversationId: 's',
    enableThinking: '8',
  });
  expect(
    queueMessage({ ...fixture, clientMessageId: 'second', question: 'second' }),
  ).toBe(true);
  expect(enqueue('third')).toBe(true);
  expect(enqueue('third')).toBe(false);
  await run;
  expect(
    mockRequest.mock.calls.map(([item]) => [
      item.question,
      item.enableThinking,
    ]),
  ).toEqual([
    ['first', '8'],
    ['second', '0'],
    ['third', '5'],
  ]);
  expect(session().queue).toEqual([]);
  expect(mockLookup).not.toHaveBeenCalled();
});

test('does not dispatch a queued entry after a terminal queue shutdown', async () => {
  mockRequest.mockResolvedValueOnce(
    response([
      ...frames.slice(0, -1),
      { ...frames.at(-1), queue_enabled: false },
    ]),
  );
  const run = send();
  enqueue('next');
  await run;
  expect(mockRequest).toHaveBeenCalledTimes(1);
  expect(session().queue?.map((x) => x.clientMessageId)).toEqual(['next']);
  expect(enqueue('disabled')).toBe(false);
});

test('does not transfer drafts to a new account or accept another chat or tenant', async () => {
  const run = send();
  expect(
    queueMessage({ ...fixture, clientMessageId: 'alt', tenantId: 'other' }),
  ).toBe(false);
  expect(
    queueMessage({ ...fixture, clientMessageId: 'alt', chatId: 'other' }),
  ).toBe(false);
  expect(enqueue('next')).toBe(true);
  mockIdentity = 'new user';
  await run;
  expect(session()).toBeUndefined();
  expect(mockRequest).toHaveBeenCalledTimes(1);
});

test('manual stop disconnects the active request if interrupt is rejected', async () => {
  let finish!: () => void;
  const wait = new Promise<void>((resolve) => {
    finish = resolve;
  });
  async function* delayed() {
    yield frames[0];
    await wait;
    yield frames.at(-1);
  }
  mockRequest.mockResolvedValueOnce(response(delayed()));
  mockInterrupt.mockResolvedValue({ status: 'rejected' });
  mockLookup.mockResolvedValue({
    creation: 'created',
    released: true,
    turn_id: 't1',
  });
  const run = send();
  enqueue('next');
  await new Promise((resolve) => setTimeout(resolve, 0));
  await stopTurn('s');
  expect(session().abortController?.signal.aborted).toBe(true);
  finish();
  await run;
  expect(mockRequest).toHaveBeenCalledTimes(1);
  expect(session().paused).toBe(true);
});

test.each(outcomes.receipts)(
  'reconciles $creation after losing the response',
  async (receipt) => {
    mockRequest.mockResolvedValueOnce(
      response(receipt.creation === 'rejected' ? [receipt] : []),
    );
    mockLookup.mockResolvedValueOnce(receipt);
    await send();
    expect(mockRequest).toHaveBeenCalledTimes(1);
    expect(session().paused).toBe(true);
    expect(session().prediction).toBeUndefined();
    expect(fixture.refreshTitle).not.toHaveBeenCalled();
    if (receipt.creation === 'created' || receipt.creation === 'deleted') {
      expect(session().messages).toHaveLength(1);
      expect(session().queue?.length ?? 0).toBe(0);
    } else {
      expect(session().messages).toHaveLength(
        receipt.creation === 'rejected' ? 0 : 2,
      );
      expect(session().queue?.[0]?.state).toBe(receipt.creation);
    }
  },
);

test('a lost first frame freezes the original ID and never resends automatically', async () => {
  mockRequest.mockRejectedValueOnce(new Error('disconnected'));
  mockLookup.mockResolvedValueOnce({ creation: 'not_found' });
  const run = send();
  enqueue('next');
  await run;
  expect(mockLookup).toHaveBeenCalledWith('c', 's', undefined, 'first');
  expect(session().queue?.[0]).toMatchObject({
    clientMessageId: 'first',
    state: 'not_found',
  });
  expect(session().messages).toHaveLength(2);
  expect(mockRequest).toHaveBeenCalledTimes(1);
});

test('creation rejection restores an editable draft, save failure keeps the question', async () => {
  mockRequest.mockResolvedValueOnce(response([{ creation: 'rejected' }]));
  await send();
  expect(session().messages).toHaveLength(0);
  expect(session().queue?.[0]).toMatchObject({
    state: 'rejected',
    question: 'first',
  });
  state().appendQuestion('s', {
    role: MessageType.User,
    id: 'first',
    content: 'first',
  });
  state().patchSession('s', { queue: [] });
  mockRequest.mockResolvedValueOnce(
    response([
      ...frames.slice(0, -1),
      {
        ...frames.at(-1),
        saved: false,
        phase: 'failed',
        error_code: 'save_failed',
      },
    ]),
  );
  const run = send();
  enqueue('next');
  await run;
  expect(session().messages).toHaveLength(2);
  expect(session().messages[1].error_code).toBe('save_failed');
  expect(session().queue).toHaveLength(1);
  expect(mockRequest).toHaveBeenCalledTimes(2);
});

test('config drift pauses a queued session across cache eviction', async () => {
  mockGetChat.mockResolvedValueOnce({
    data: { data: { tenant_id: 't', llm_id: 'other', config_version: 'v2' } },
  });
  const run = send();
  enqueue('next');
  await run;
  for (let i = 0; i < 20; i++) state().ensureSession(`idle-${i}`, 'c');
  expect(session().queue?.[0]).toMatchObject({
    state: 'changed',
    configVersion: 'v1',
  });
  expect(mockRequest).toHaveBeenCalledTimes(1);
});

test('an edited draft resumes automatically only after editing ends', async () => {
  const run = send();
  enqueue('editing');
  changeQueue('s', 'editing', { editing: true });
  await run;
  await sendNow('s', 'editing');
  expect(mockRequest).toHaveBeenCalledTimes(1);
  expect(session().queue?.[0]?.question).toBe('editing');
  changeQueue('s', 'editing', {
    editing: false,
    question: 'revised',
    clientMessageId: 'revised',
  });
  await new Promise((resolve) => setTimeout(resolve, 0));
  expect(mockRequest.mock.calls[1][0].question).toBe('revised');
});

test('stops reading after a terminal frame and preserves drafts on application errors', async () => {
  let readPastFinal = false;
  async function* stream() {
    yield* frames;
    readPastFinal = true;
  }
  mockRequest.mockResolvedValueOnce(response(stream()));
  mockGetChat.mockResolvedValueOnce({ data: { code: 500, data: null } });
  const run = send();
  enqueue('queued');
  await run;
  expect(readPastFinal).toBe(false);
  expect(session().paused).toBe(true);
  expect(session().queue?.[0].question).toBe('queued');
  await sendNow('s', 'queued');
  expect(mockRequest).toHaveBeenCalledTimes(2);
});

test('manual send cannot bypass a failed save', async () => {
  mockRequest.mockResolvedValueOnce(
    response([
      ...frames.slice(0, -1),
      {
        ...frames.at(-1),
        saved: false,
        phase: 'failed',
        error_code: 'save_failed',
      },
    ]),
  );
  const run = send();
  enqueue('queued');
  await run;
  await sendNow('s', 'queued');
  expect(mockRequest).toHaveBeenCalledTimes(1);
});

test('a confirmed retry resumes the remaining queue', async () => {
  mockRequest.mockResolvedValueOnce(response([]));
  mockLookup.mockResolvedValueOnce({ creation: 'not_found' });
  const run = send();
  enqueue('next');
  await run;
  mockRequest.mockResolvedValueOnce(titleResponse());
  await checkQueuedMessage(session().queue![0]);
  expect(fixture.refreshTitle).toHaveBeenCalledWith('c');
  expect(fixture.refreshTitle.mock.invocationCallOrder[0]).toBeLessThan(
    mockRequest.mock.invocationCallOrder[2],
  );
  expect(mockRequest.mock.calls.map(([item]) => item.question)).toEqual([
    'first',
    'first',
    'next',
  ]);
});

test('retry restores a missing optimistic pair without replacing newer history', async () => {
  mockRequest.mockResolvedValueOnce(response([]));
  mockLookup.mockResolvedValueOnce({ creation: 'not_found' });
  await send();
  const history = [
    { id: 'other', role: MessageType.User, content: 'other question' },
    { id: 'other', role: MessageType.Assistant, content: 'other answer' },
  ];
  state().hydrateFromServer('s', history);
  await checkQueuedMessage(session().queue![0]);
  expect(session().messages.slice(0, 2)).toEqual(history);
  expect(session().messages.slice(2)).toMatchObject([
    { role: MessageType.User, content: 'first' },
    { role: MessageType.Assistant },
  ]);
  expect(mockRequest.mock.calls[1][0].clientMessageId).toBe('first');
});

test('discarding an unsubmitted draft clears only its own placeholder', async () => {
  mockRequest.mockResolvedValueOnce(response([]));
  mockLookup.mockResolvedValueOnce({ creation: 'not_found' });
  const run = send();
  enqueue('next');
  await run;
  discardDraft(session().queue![0]);
  expect(session().messages).toEqual([]);
  await sendNow('s', 'next');
  expect(mockRequest.mock.calls[1][0].question).toBe('next');
  expect(session().lastOptions?.enableThinking).toBe('5');
});

test('a missing operation unlocks a draft once the target is released', async () => {
  await send();
  enqueue('selected');
  changeQueue('s', 'selected', {
    state: 'unknown',
    operationId: 'op',
    targetTurnId: 't1',
  });
  state().patchSession('s', { priority: 'selected', paused: true });
  mockLookup.mockResolvedValueOnce({ released: true, operations: {} });
  await checkQueuedMessage(session().queue![0]);
  expect(session().priority).toBeUndefined();
  expect(session().queue?.[0]).toMatchObject({
    state: undefined,
    operationId: undefined,
    targetTurnId: undefined,
  });
});

test('recovering a lost final frame restores the draft and title hint without draining the queue', async () => {
  mockRequest.mockResolvedValueOnce(response(frames.slice(0, -1)));
  mockHistory.mockResolvedValueOnce([
    { role: 'user', content: 'first', id: 'q1' },
    { role: 'assistant', content: 'answer', id: 'q1', turn_id: 't1' },
  ]);
  mockLookup.mockResolvedValueOnce({
    turn_id: 't1',
    title_pending: true,
    creation: 'created',
    phase: 'completed',
    saved: true,
    released: true,
  });
  const run = send();
  enqueue('next');
  state().patchSession('s', { priority: 'next' });
  expect((await run).ok).toBe(true);
  expect(session().prediction).toEqual({ turnId: 't1' });
  expect(fixture.refreshTitle).toHaveBeenCalledWith('c');
  expect(session().priority).toBeUndefined();
  expect(session().paused).toBe(true);
});

test('keeps drafts out of a queue with incomplete settings', async () => {
  const run = send();
  expect(queueMessage({ ...fixture, clientMessageId: 'a', tenantId: '' })).toBe(
    false,
  );
  expect(
    queueMessage({ ...fixture, clientMessageId: 'b', configVersion: '' }),
  ).toBe(false);
  await run;
  expect(session().queue).toBeUndefined();
});

test('a deleted terminal frame discards generated text and pauses the queue', async () => {
  mockRequest.mockResolvedValueOnce(
    response([frames[0], { ...frames.at(-1), creation: 'deleted', seq: 2 }]),
  );
  const run = send();
  enqueue('next');
  await run;
  expect(session().messages).toHaveLength(0);
  expect(session().paused).toBe(true);
  expect(session().queue?.[0].question).toBe('next');
  expect(mockLookup).not.toHaveBeenCalled();
});

test('deleting the active question releases the queue selection', async () => {
  const run = send();
  enqueue('next');
  state().patchSession('s', { priority: 'next' });
  state().removeMessageById('s', 'first');
  await run;
  expect(session()).toMatchObject({
    paused: true,
    isStreaming: false,
    priority: undefined,
    current: undefined,
  });
  expect(session().queue?.[0].question).toBe('next');
});

test.each(['direct', 'stale', 'check'])(
  'waits for release before the selected follow-up (%s)',
  async (path) => {
    let finish!: () => void;
    const gate = new Promise<void>((resolve) => {
      finish = resolve;
    });
    async function* delayed() {
      yield frames[0];
      await gate;
      yield { ...frames.at(-1), phase: 'interrupted', seq: 2 };
    }
    mockRequest.mockResolvedValueOnce(response(delayed()));
    if (path === 'stale') {
      mockInterrupt.mockResolvedValueOnce({
        status: 'rejected',
        error_code: 'stale_attempt',
      });
      mockLookup.mockResolvedValueOnce({
        turn_id: 't1',
        attempt_id: 'p2',
        phase: 'running',
        capabilities: { interrupt: true },
      });
    }
    if (path === 'check')
      mockInterrupt.mockResolvedValueOnce({ status: 'unknown' });
    mockInterrupt.mockResolvedValue({ status: 'stopping' });
    const run = send();
    enqueue('second');
    enqueue('third');
    await new Promise((resolve) => setTimeout(resolve, 0));
    await sendNow('s', 'third');
    if (path === 'check') {
      const selected = session().queue![1];
      mockLookup.mockResolvedValueOnce({
        turn_id: 't1',
        operations: { [selected.operationId!]: 'stopping' },
      });
      await checkQueuedMessage(selected);
      expect(session().priority).toBe('third');
      expect(session().paused).toBe(false);
    }
    expect(mockInterrupt).toHaveBeenCalledTimes(path === 'stale' ? 2 : 1);
    if (path === 'stale') expect(mockInterrupt.mock.calls[1][3]).toBe('p2');
    expect(mockRequest).toHaveBeenCalledTimes(1);
    finish();
    await run;
    expect(mockRequest.mock.calls.map(([item]) => item.question)).toEqual([
      'first',
      'third',
      'second',
    ]);
  },
);
