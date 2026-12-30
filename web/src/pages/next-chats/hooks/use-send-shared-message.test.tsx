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

import { StrictMode } from 'react';
import { act, renderHook } from '@testing-library/react';
import { MessageType, SharedFrom } from '@/constants/chat';
import { useSendSharedMessage } from './use-send-shared-message';

const mockPredict = jest.fn();
const mockSetValue = jest.fn();
let mockDraft = '';
const mockSend = jest.fn();
const mockMessages = [
  {
    session_id: 'session',
    turn_id: 'turn',
    role: MessageType.Assistant,
    content: 'Done',
  },
];
const mockParams = new URLSearchParams('shared_id=chat');
jest.mock('react-router', () => ({ useSearchParams: () => [mockParams] }));
jest.mock('@/services/next-chat-service', () => ({
  requestChatTurnText: (...args: unknown[]) => mockPredict(...args),
}));
jest.mock('@/components/ui/message', () => ({ error: jest.fn() }));
jest.mock('@/hooks/use-chat-request', () => ({
  useFetchExternalChatInfo: () => ({ data: {} }),
}));
jest.mock('@/hooks/logic-hooks', () => ({
  useHandleMessageInputChange: () => ({
    value: mockDraft,
    setValue: mockSetValue,
  }),
  useSelectDerivedMessages: () => ({ derivedMessages: mockMessages }),
  useSendMessageWithSse: () => ({ answer: {}, send: mockSend, done: true }),
}));
describe('shared Chat drafts', () => {
  beforeEach(() => {
    jest.useFakeTimers();
    jest.clearAllMocks();
    mockDraft = '';
    mockParams.delete('from');
  });
  afterEach(() => jest.useRealTimers());
  it('creates one session when Strict Mode replays the opening effect', async () => {
    renderHook(useSendSharedMessage, { wrapper: StrictMode });
    await act(async () => {
      await jest.advanceTimersByTimeAsync(10);
    });
    expect(mockSend).toHaveBeenCalledTimes(1);
  });

  it('uses the saved chatbot turn and fills the draft without submitting it', async () => {
    mockPredict.mockResolvedValueOnce('Translate it');
    const { result, rerender } = renderHook(useSendSharedMessage);
    await act(async () => {
      await jest.advanceTimersByTimeAsync(310);
    });
    expect(mockPredict).toHaveBeenCalledWith(
      'chat',
      'session',
      'turn',
      'chatbotPrediction',
    );
    expect(result.current.draft.promptSuggestion).toBe('Translate it');
    act(() => result.current.draft.onAcceptSuggestion());
    expect(mockSetValue).toHaveBeenCalledWith('Translate it');
    mockDraft = 'Translate it';
    rerender();
    expect(result.current.draft.promptSuggestion).toBeUndefined();
    mockDraft = '';
    rerender();
    expect(result.current.draft.promptSuggestion).toBe('Translate it');
    act(() => result.current.draft.onAcceptSuggestion());
    expect(mockSetValue).toHaveBeenCalledTimes(2);
    expect(mockPredict).toHaveBeenCalledTimes(1);
    expect(mockSend).toHaveBeenCalledTimes(1);
    expect(mockSend).toHaveBeenCalledWith('/api/v1/chatbots/chat/completions', {
      question: '',
    });
  });
  it('does not request a chatbot draft for an Agent', async () => {
    mockParams.set('from', SharedFrom.Agent);
    renderHook(useSendSharedMessage);
    await act(async () => {
      await jest.advanceTimersByTimeAsync(310);
    });
    expect(mockPredict).not.toHaveBeenCalled();
  });
});
