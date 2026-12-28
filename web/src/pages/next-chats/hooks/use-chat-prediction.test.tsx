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

import { useChatStreamStore } from '../chat-stream/store';
import { act, renderHook } from '@testing-library/react';
import { useChatPrediction } from './use-chat-prediction';

const mockPredict = jest.fn();
jest.mock('@/services/next-chat-service', () => ({
  requestChatTurnText: (...args: unknown[]) => mockPredict(...args),
}));

const initialProps = {
  chatId: 'chat',
  sessionId: 'session',
  lastTurnId: 'id',
  blocked: false,
  hidden: false,
  setValue: jest.fn(),
};

const store = useChatStreamStore.getState;
function complete(sessionId: string, turnId: string) {
  store().ensureSession(sessionId, 'chat');
  store().patchSession(sessionId, { prediction: { turnId } });
}
const settle = () =>
  act(async () => {
    await jest.advanceTimersByTimeAsync(310);
  });

describe('Chat prediction', () => {
  beforeEach(() => {
    jest.useFakeTimers();
    mockPredict.mockReset();
    initialProps.setValue.mockClear();
    useChatStreamStore.setState({ sessions: {} });
    complete('session', 'id');
  });
  afterEach(() => jest.useRealTimers());

  it('restores the same draft after repeated acceptance, typing or attachments', async () => {
    mockPredict.mockResolvedValue('Add a table');
    const { result, rerender } = renderHook(useChatPrediction, {
      initialProps,
    });
    await settle();
    for (const accept of [true, false, true]) {
      expect(result.current.promptSuggestion).toBe('Add a table');
      if (accept) act(() => result.current.onAcceptSuggestion());
      rerender({ ...initialProps, hidden: true });
      expect(result.current.promptSuggestion).toBeUndefined();
      rerender(initialProps);
      expect(result.current.promptSuggestion).toBe('Add a table');
    }
    await settle();
    expect(initialProps.setValue).toHaveBeenCalledTimes(2);
    expect(mockPredict).toHaveBeenCalledTimes(1);
  });

  it('keeps predictions isolated when a background answer finishes late', async () => {
    let finish!: (text: string) => void;
    mockPredict
      .mockReturnValueOnce(
        new Promise((resolve) => {
          finish = resolve;
        }),
      )
      .mockResolvedValueOnce('second');
    complete('other', 'next');
    const { result, rerender } = renderHook(useChatPrediction, {
      initialProps,
    });
    await settle();
    rerender({ ...initialProps, sessionId: 'other', lastTurnId: 'next' });
    await settle();
    await act(async () => finish('first'));
    expect(result.current.promptSuggestion).toBe('second');
    rerender(initialProps);
    expect(result.current.promptSuggestion).toBe('first');
    expect(mockPredict).toHaveBeenCalledTimes(2);
  });

  it('ignores a late response after dismissal or a new turn', async () => {
    let finish!: (text: string) => void;
    mockPredict
      .mockReturnValueOnce(
        new Promise((resolve) => {
          finish = resolve;
        }),
      )
      .mockResolvedValueOnce('Next');
    const { result, rerender } = renderHook(useChatPrediction, {
      initialProps,
    });
    await settle();
    act(() => result.current.onDismissSuggestion?.());
    act(() => complete('session', 'next'));
    rerender({ ...initialProps, lastTurnId: 'next' });
    await settle();
    await act(async () => finish('Late'));
    expect(result.current.promptSuggestion).toBe('Next');
  });

  it('ignores an empty shared turn ID', async () => {
    renderHook(useChatPrediction, {
      initialProps: { ...initialProps, shared: true, lastTurnId: '' },
    });
    await settle();
    expect(mockPredict).not.toHaveBeenCalled();
  });

  it('leaves a regular session untouched when a shared draft unmounts', async () => {
    const original = store().sessions.session;
    mockPredict.mockResolvedValue('Shared draft');
    const { result, unmount } = renderHook(useChatPrediction, {
      initialProps: { ...initialProps, shared: true },
    });
    await settle();
    expect(result.current.promptSuggestion).toBe('Shared draft');
    act(() => result.current.onDismissSuggestion?.());
    await settle();
    expect(result.current.promptSuggestion).toBeUndefined();
    expect(mockPredict).toHaveBeenCalledTimes(1);
    unmount();
    expect(store().sessions.session).toBe(original);
  });

  it.each(['blocked', 'hidden'] as const)(
    'defers the request while %s',
    async (flag) => {
      mockPredict.mockResolvedValue('Add a table');
      const { result, rerender } = renderHook(useChatPrediction, {
        initialProps: { ...initialProps, [flag]: true },
      });
      await settle();
      expect(mockPredict).not.toHaveBeenCalled();
      rerender(initialProps);
      await settle();
      expect(result.current.promptSuggestion).toBe('Add a table');
    },
  );

  it('cancels the delay if the user dismisses before a suggestion arrives', async () => {
    const { result } = renderHook(useChatPrediction, { initialProps });
    act(() => result.current.onDismissSuggestion?.());
    await act(async () => {
      jest.advanceTimersByTime(400);
    });
    expect(mockPredict).not.toHaveBeenCalled();
  });

  it('dismisses a suggestion for this turn only', async () => {
    mockPredict.mockResolvedValue('Add a table');
    const { result, rerender } = renderHook(useChatPrediction, {
      initialProps,
    });
    await act(async () => {
      jest.advanceTimersByTime(300);
    });
    expect(result.current.promptSuggestion).toBe('Add a table');
    act(() => result.current.onDismissSuggestion?.());
    expect(result.current.promptSuggestion).toBeUndefined();
    act(() => complete('session', 'next'));
    rerender({ ...initialProps, lastTurnId: 'next' });
    await act(async () => {
      jest.advanceTimersByTime(300);
    });
    expect(result.current.promptSuggestion).toBe('Add a table');
  });
});
