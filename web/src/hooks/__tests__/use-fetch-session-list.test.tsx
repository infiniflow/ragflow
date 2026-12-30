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

import { renderHook } from '@testing-library/react';
import {
  QueryClient,
  QueryClientProvider,
  QueryObserver,
} from '@tanstack/react-query';
import {
  ChatSessionKeys,
  useRefreshChatTitle,
  useFetchSessionList,
} from '../use-chat-request';

const mockUseSessionList = jest.fn();
let mockSearchString = '';

jest.mock('react-router', () => ({
  ...jest.requireActual('react-router'),
  useParams: () => ({ id: 'chat-1' }),
}));

jest.mock('@/services/next-chat-service', () => ({
  __esModule: true,
  default: {},
}));

jest.mock('../use-session-list', () => ({
  useSessionList: (options: unknown) => mockUseSessionList(options),
}));

jest.mock('../logic-hooks/use-change-search', () => ({
  useHandleSearchStrChange: () => ({
    searchString: mockSearchString,
    handleInputChange: jest.fn(),
    setSearchString: jest.fn(),
  }),
}));

describe('useFetchSessionList search count', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockUseSessionList.mockReturnValue({
      data: [
        { id: 'session-1', name: 'Alpha' },
        { id: 'session-2', name: 'Beta' },
        { id: 'session-3' },
      ],
      total: 20,
    });
  });

  it.each([
    {
      label: 'empty',
      keyword: '',
      expectedNames: ['Alpha', 'Beta', undefined],
      expectedTotal: 20,
    },
    {
      label: 'whitespace-only',
      keyword: '   ',
      expectedNames: ['Alpha', 'Beta', undefined],
      expectedTotal: 20,
    },
    {
      label: 'matching',
      keyword: ' Alpha ',
      expectedNames: ['Alpha'],
      expectedTotal: 1,
    },
    {
      label: 'non-matching',
      keyword: 'missing',
      expectedNames: [],
      expectedTotal: 0,
    },
  ])(
    'returns the expected list and count for a $label keyword',
    ({ keyword, expectedNames, expectedTotal }) => {
      mockSearchString = keyword;
      const { result } = renderHook(() => useFetchSessionList());

      expect(result.current.data.map((session) => session.name)).toEqual(
        expectedNames,
      );
      expect(result.current.total).toBe(expectedTotal);
    },
  );
});

it('refreshes the saved title even when the first list refresh is still pending', async () => {
  jest.useFakeTimers();
  const client = new QueryClient();
  const queryKey = ChatSessionKeys.list('chat');
  const queryFn = jest
    .fn()
    .mockImplementationOnce(() => new Promise(() => {}))
    .mockResolvedValue('Generated');
  const observer = new QueryObserver(client, {
    queryKey,
    queryFn,
    initialData: 'Preview',
    staleTime: Infinity,
  });
  const unsubscribe = observer.subscribe(() => {});
  try {
    const { result } = renderHook(useRefreshChatTitle, {
      wrapper: ({ children }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    });
    result.current('chat');
    await jest.advanceTimersByTimeAsync(2000);
    expect(queryFn).toHaveBeenCalledTimes(1);
    await jest.advanceTimersByTimeAsync(9000);
    expect(client.getQueryData(queryKey)).toBe('Generated');
  } finally {
    unsubscribe();
    client.clear();
    jest.useRealTimers();
  }
});
