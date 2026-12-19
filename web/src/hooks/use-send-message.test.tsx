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
import { ReadableStream, TextDecoderStream } from 'node:stream/web';
import { MessageEventType, useSendMessageBySSE } from './use-send-message';

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn() },
}));

jest.mock('@/utils/authorization-util', () => ({
  getAuthorization: () => 'test-token',
}));

const frame = (messageId: string, content: string) => ({
  event: MessageEventType.Message,
  message_id: messageId,
  session_id: 'session-1',
  data: { content },
});

// An SSE response whose frames and end are driven by the test.
const createSseResponse = () => {
  let controller!: ReadableStreamDefaultController<Uint8Array>;
  const body = new ReadableStream<Uint8Array>({
    start(streamController) {
      controller = streamController;
    },
  });

  return {
    response: {
      ok: true,
      status: 200,
      body,
      clone: () => ({
        json: () => Promise.reject(new SyntaxError('SSE is not JSON')),
      }),
    } as unknown as Response,
    emit(value: unknown) {
      controller.enqueue(
        new TextEncoder().encode(`data: ${JSON.stringify(value)}\n\n`),
      );
    },
    close() {
      controller.close();
    },
  };
};

const settle = async (update: () => unknown = () => {}) => {
  await act(async () => {
    await update();
    await jest.advanceTimersByTimeAsync(0);
  });
};

describe('useSendMessageBySSE', () => {
  const originalFetch = globalThis.fetch;
  const originalTextDecoderStream = globalThis.TextDecoderStream;
  const mockFetch = jest.fn();

  beforeEach(() => {
    jest.useFakeTimers();
    jest.spyOn(console, 'log').mockImplementation(() => {});
    mockFetch.mockReset();
    globalThis.fetch = mockFetch;
    // jsdom does not provide TextDecoderStream.
    Object.assign(globalThis, { TextDecoderStream });
  });

  afterEach(() => {
    jest.useRealTimers();
    jest.restoreAllMocks();
    globalThis.fetch = originalFetch;
    globalThis.TextDecoderStream = originalTextDecoderStream;
  });

  it('keeps the final events until the cleanup delay after a request completes', async () => {
    const turn = createSseResponse();
    mockFetch.mockResolvedValueOnce(turn.response);
    const { result } = renderHook(() => useSendMessageBySSE('/agent'));

    await settle(() => {
      const request = result.current.send({ query: 'first' });
      turn.emit(frame('message-1', 'First answer.'));
      turn.close();
      return request;
    });

    expect(result.current.done).toBe(true);
    expect(result.current.answerList).toEqual([
      frame('message-1', 'First answer.'),
    ]);

    await settle(() => jest.advanceTimersByTimeAsync(1000));
    expect(result.current.answerList).toEqual([]);
  });

  it('does not mix a new turn into the previous one or clear it at the previous cleanup deadline', async () => {
    const first = createSseResponse();
    const second = createSseResponse();
    mockFetch
      .mockResolvedValueOnce(first.response)
      .mockResolvedValueOnce(second.response);
    const { result } = renderHook(() => useSendMessageBySSE('/agent'));

    await settle(() => {
      const request = result.current.send({ query: 'first' });
      first.emit(frame('message-1', 'First answer.'));
      first.close();
      return request;
    });

    await settle(() => jest.advanceTimersByTimeAsync(100));
    let secondRequest!: Promise<unknown>;
    await settle(() => {
      secondRequest = result.current.send({ query: 'second' });
      second.emit(frame('message-2', 'Second prefix.'));
    });

    expect(result.current.done).toBe(false);
    expect(result.current.answerList).toEqual([
      frame('message-2', 'Second prefix.'),
    ]);

    // Past the first request's cleanup deadline.
    await settle(() => jest.advanceTimersByTimeAsync(1000));
    expect(result.current.answerList).toEqual([
      frame('message-2', 'Second prefix.'),
    ]);

    await settle(() => {
      second.emit(frame('message-2', 'Second suffix.'));
      second.close();
      return secondRequest;
    });

    expect(result.current.done).toBe(true);
    expect(result.current.answerList).toEqual([
      frame('message-2', 'Second prefix.'),
      frame('message-2', 'Second suffix.'),
    ]);
  });

  it('ignores a superseded request that settles after the next one starts', async () => {
    const stale = createSseResponse();
    const current = createSseResponse();
    mockFetch
      .mockResolvedValueOnce(stale.response)
      .mockResolvedValueOnce(current.response);
    const { result } = renderHook(() => useSendMessageBySSE('/agent'));

    let staleRequest!: Promise<unknown>;
    await settle(() => {
      staleRequest = result.current.send({ query: 'stopped' });
      stale.emit(frame('message-1', 'Stopped answer.'));
    });
    await settle(() => {
      result.current.stopOutputMessage();
      result.current.send({ query: 'next' });
      current.emit(frame('message-2', 'Next answer.'));
    });

    await settle(() => {
      stale.emit(frame('message-1', 'Late frame.'));
      stale.close();
      return staleRequest;
    });

    expect(result.current.done).toBe(false);
    expect(result.current.answerList).toEqual([
      frame('message-2', 'Next answer.'),
    ]);

    await settle(() => jest.advanceTimersByTimeAsync(1000));
    expect(result.current.answerList).toEqual([
      frame('message-2', 'Next answer.'),
    ]);
  });
});
