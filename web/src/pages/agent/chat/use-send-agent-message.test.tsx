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

import { act, renderHook } from '@testing-library/react';
import { MessageEventType } from '@/hooks/use-send-message';
import { MessageType } from '@/constants/chat';
import { removeThinkSection } from '@/utils/chat';
import {
  findMessageFromList,
  useSendAgentMessage,
} from './use-send-agent-message';

let mockAnswerList: any[] = [];
let mockDone = true;
const mockSend = jest.fn();
const mockAddNewestOneAnswer = jest.fn();

jest.mock('@/hooks/use-send-message', () => ({
  // Mirrors the real MessageEventType enum; the real module cannot be
  // requireActual'd here because it pulls in eventsource-parser's
  // TransformStream, which jsdom does not provide.
  MessageEventType: {
    WorkflowStarted: 'workflow_started',
    NodeStarted: 'node_started',
    NodeFinished: 'node_finished',
    Message: 'message',
    MessageEnd: 'message_end',
    WorkflowFinished: 'workflow_finished',
    UserInputs: 'user_inputs',
    WaitingForUser: 'waiting_for_user',
    NodeLogs: 'node_logs',
  },
  useSendMessageBySSE: () => ({
    send: mockSend,
    answerList: mockAnswerList,
    done: mockDone,
    setDone: jest.fn(),
    resetAnswerList: jest.fn(),
    stopOutputMessage: jest.fn(),
  }),
}));

jest.mock('@/hooks/logic-hooks', () => ({
  // Fully mocked: the real module imports eventsource-parser, which needs
  // TransformStream (unavailable in jsdom).
  useHandleMessageInputChange: () => ({
    handleInputChange: jest.fn(),
    value: '',
    setValue: jest.fn(),
  }),
  useSelectDerivedMessages: () => ({
    derivedMessages: [],
    setDerivedMessages: jest.fn(),
    virtualizer: {},
    messageContainerRef: { current: null },
    removeLatestMessage: jest.fn(),
    removeMessageById: jest.fn(),
    addNewestOneQuestion: jest.fn(),
    addNewestOneAnswer: mockAddNewestOneAnswer,
    removeAllMessages: jest.fn(),
    removeAllMessagesExceptFirst: jest.fn(),
    scrollToBottom: jest.fn(),
    addPrologue: jest.fn(),
  }),
}));

jest.mock('react-router', () => ({
  useParams: () => ({}),
  useSearchParams: () => [new URLSearchParams(), jest.fn()],
}));

jest.mock('../hooks/use-get-begin-query', () => ({
  useIsTaskMode: () => false,
  useSelectBeginNodeDataInputs: () => [],
}));

const messageFrame = (sessionId: string, content: string) => ({
  event: MessageEventType.Message,
  data: { content, session_id: sessionId, audio_binary: '', outputs: {} },
  message_id: 'message-1',
  session_id: sessionId,
  created_at: 0,
  task_id: 'task-1',
});

const renderSendAgentMessage = (activeSessionId: string | undefined) =>
  renderHook(
    (props: { activeSessionId: string | undefined }) =>
      useSendAgentMessage({ activeSessionId: props.activeSessionId }),
    { initialProps: { activeSessionId } },
  );

describe('useSendAgentMessage session-scoped stream gating', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockAnswerList = [];
    mockDone = true;
  });

  it('does not apply frames whose session_id differs from activeSessionId', () => {
    const { rerender } = renderSendAgentMessage('session-b');
    mockAnswerList = [messageFrame('session-a', 'hello')];
    rerender({ activeSessionId: 'session-b' });
    expect(mockAddNewestOneAnswer).not.toHaveBeenCalled();
  });

  it('applies frames whose session_id matches activeSessionId', () => {
    const { rerender } = renderSendAgentMessage('session-a');
    mockAnswerList = [messageFrame('session-a', 'hello')];
    rerender({ activeSessionId: 'session-a' });
    expect(mockAddNewestOneAnswer).toHaveBeenCalledTimes(1);
    expect(mockAddNewestOneAnswer).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'message-1', answer: 'hello' }),
    );
  });

  it('keeps applying frames that carry no session id', () => {
    const { rerender } = renderSendAgentMessage('');
    mockAnswerList = [
      {
        event: MessageEventType.Message,
        data: { content: 'legacy frame' },
        message_id: 'message-2',
      },
    ];
    rerender({ activeSessionId: '' });
    expect(mockAddNewestOneAnswer).toHaveBeenCalledTimes(1);
    expect(mockAddNewestOneAnswer).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'message-2', answer: 'legacy frame' }),
    );
  });

  it('replays the streamed answer when switching back to the stream session', () => {
    const { rerender } = renderSendAgentMessage('session-b');
    mockAnswerList = [messageFrame('session-a', 'hello')];
    rerender({ activeSessionId: 'session-b' });
    expect(mockAddNewestOneAnswer).not.toHaveBeenCalled();

    // A -> B -> A: the accumulated answer is re-applied without a new frame.
    rerender({ activeSessionId: 'session-a' });
    expect(mockAddNewestOneAnswer).toHaveBeenCalledTimes(1);
  });

  it('re-applies the streamed answer after external hydration replaced the list', async () => {
    const { result, rerender } = renderSendAgentMessage('session-a');
    mockAnswerList = [messageFrame('session-a', 'hello')];
    rerender({ activeSessionId: 'session-a' });
    expect(mockAddNewestOneAnswer).toHaveBeenCalledTimes(1);

    // SessionChat hydrates persisted messages and asks for a re-apply.
    await act(async () => {
      result.current.reapplyStreamedAnswer();
    });
    expect(mockAddNewestOneAnswer).toHaveBeenCalledTimes(2);
  });

  it('still applies frames when no activeSessionId is provided', () => {
    const { rerender } = renderSendAgentMessage(undefined);
    mockAnswerList = [messageFrame('session-a', 'hello')];
    rerender({ activeSessionId: undefined });
    expect(mockAddNewestOneAnswer).toHaveBeenCalledTimes(1);
  });

  it('records the session a request is sent to before the first frame', async () => {
    mockSend.mockResolvedValue({
      response: { ok: true, status: 200 },
      data: { code: 0 },
    });
    const { result } = renderSendAgentMessage('session-new');
    await act(async () => {
      await result.current.sendMessage({
        message: { id: 'q1', content: 'hi', role: MessageType.User },
        exploreSessionId: 'session-new',
      });
    });
    expect(result.current.requestedSessionId).toBe('session-new');
  });
});

describe('findMessageFromList memory errors', () => {
  it.each([
    [
      MessageEventType.NodeFinished,
      { outputs: { memory_error: 'failed' } },
      'failed',
    ],
    [
      MessageEventType.Message,
      { content: 'hello', memory_error: 'failed' },
      'failed',
    ],
    [MessageEventType.Message, { content: 'hello' }, undefined],
  ])('extracts memory_error from %s with data %j', (event, data, expected) => {
    mockAnswerList = [{ ...messageFrame('session-a', 'hello'), event, data }];
    expect(findMessageFromList(mockAnswerList).memory_error).toBe(expected);
  });
});

it.each(['Reasoning\n~~~xml\n', 'Reasoning\n~~~xml\nexample\n~~~'])(
  'ends recorded reasoning before the answer for %j',
  (reasoning) => {
    const marker = messageFrame('session-a', '');
    const frames = [
      {
        ...marker,
        data: { ...marker.data, start_to_think: true },
      },
      messageFrame('session-a', reasoning),
      {
        ...marker,
        data: { ...marker.data, end_to_think: true },
      },
      messageFrame('session-a', 'Visible answer.'),
    ];

    expect(removeThinkSection(findMessageFromList(frames).content)).toBe(
      'Visible answer.',
    );
  },
);
