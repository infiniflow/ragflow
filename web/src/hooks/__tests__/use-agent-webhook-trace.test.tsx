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

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { useFetchWebhookTrace } from '../use-agent-request';

jest.mock('react-router', () => ({
  ...jest.requireActual('react-router'),
  useParams: () => ({ id: 'canvas-1' }),
}));
jest.mock('@/services/next-chat-service', () => ({
  __esModule: true,
  default: {},
}));
jest.mock('@/services/agent-service', () => ({
  __esModule: true,
  default: {},
  fetchWebhookTrace: jest.fn(),
}));

const agentService = require('@/services/agent-service');
const mockFetchWebhookTrace = agentService.fetchWebhookTrace as jest.Mock;

const traceResponse = (trace: Record<string, unknown>) => ({
  data: { data: trace },
});

const createWrapper = () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return ({ children }: { children: React.ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
};

const refetch = async (refetchTrace: () => Promise<unknown>) => {
  await act(async () => {
    await refetchTrace();
  });
};

describe('useFetchWebhookTrace', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('ignores production runs and discovers the next test run', async () => {
    mockFetchWebhookTrace
      .mockResolvedValueOnce(
        traceResponse({
          webhook_id: null,
          events: [],
          next_since_ts: 100,
          finished: false,
          is_test: false,
        }),
      )
      .mockResolvedValueOnce(
        traceResponse({
          webhook_id: 'production-run',
          events: [],
          next_since_ts: 110,
          finished: false,
          is_test: false,
        }),
      )
      .mockResolvedValueOnce(
        traceResponse({
          webhook_id: 'test-run',
          events: [],
          next_since_ts: 120,
          finished: false,
          is_test: true,
        }),
      )
      .mockResolvedValueOnce(
        traceResponse({
          webhook_id: 'test-run',
          events: [{ event: 'finished', data: { success: true } }],
          next_since_ts: 130,
          finished: true,
          is_test: true,
        }),
      );

    const { result } = renderHook(() => useFetchWebhookTrace(true), {
      wrapper: createWrapper(),
    });

    await waitFor(() => expect(result.current.currentNextSinceTs).toBe(100));

    await refetch(result.current.refetch);

    expect(mockFetchWebhookTrace).toHaveBeenLastCalledWith('canvas-1', {
      since_ts: 100,
    });
    await waitFor(() => expect(result.current.currentNextSinceTs).toBe(110));
    expect(result.current.currentWebhookId).toBe('');
    expect(result.current.data).toEqual({});

    await refetch(result.current.refetch);

    expect(mockFetchWebhookTrace).toHaveBeenLastCalledWith('canvas-1', {
      since_ts: 110,
    });
    await waitFor(() =>
      expect(result.current.currentWebhookId).toBe('test-run'),
    );

    await refetch(result.current.refetch);

    expect(mockFetchWebhookTrace).toHaveBeenLastCalledWith('canvas-1', {
      since_ts: 110,
      webhook_id: 'test-run',
    });
    await waitFor(() =>
      expect(result.current.data?.events).toEqual([
        { event: 'finished', data: { success: true } },
      ]),
    );
    expect(result.current.data?.is_test).toBe(true);
    expect(result.current.isPolling).toBe(false);
  });

  it('stops polling when a selected test run has expired', async () => {
    mockFetchWebhookTrace
      .mockResolvedValueOnce(
        traceResponse({
          webhook_id: null,
          events: [],
          next_since_ts: 100,
          finished: false,
          is_test: false,
        }),
      )
      .mockResolvedValueOnce(
        traceResponse({
          webhook_id: 'test-run',
          events: [],
          next_since_ts: 110,
          finished: false,
          is_test: true,
        }),
      )
      .mockResolvedValueOnce(
        traceResponse({
          webhook_id: 'test-run',
          events: [],
          next_since_ts: 110,
          finished: true,
          is_test: false,
        }),
      );

    const { result } = renderHook(() => useFetchWebhookTrace(true), {
      wrapper: createWrapper(),
    });

    await waitFor(() => expect(result.current.currentNextSinceTs).toBe(100));
    await refetch(result.current.refetch);
    await waitFor(() =>
      expect(result.current.currentWebhookId).toBe('test-run'),
    );
    await refetch(result.current.refetch);

    await waitFor(() => expect(result.current.data?.finished).toBe(true));
    expect(result.current.data?.is_test).toBe(true);
    expect(result.current.isPolling).toBe(false);
  });
});
