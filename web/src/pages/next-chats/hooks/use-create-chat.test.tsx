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

import { act, renderHook, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { useCreateChatDialog } from './use-create-chat';

// Factories only reference variables that are initialized later, so every
// mock is created inside its factory and read back through requireMock.
jest.mock('@/hooks/common-hooks', () => ({
  useSetModalState: jest.fn(),
}));
jest.mock('@/hooks/logic-hooks/navigate-hooks', () => ({
  useNavigatePage: jest.fn(),
}));
const mockDefaultLlmId = '2d8ff0a97d75431c8c91526549939328';

jest.mock('@/hooks/use-llm-request', () => ({
  useFetchDefaultModelDictionary: () => ({ llm_id: mockDefaultLlmId }),
}));
jest.mock('@/services/next-chat-service', () => ({
  __esModule: true,
  default: { createChat: jest.fn() },
}));

// eslint-disable-next-line @typescript-eslint/no-var-requires
const mockCommonHooks = jest.requireMock('@/hooks/common-hooks');
// eslint-disable-next-line @typescript-eslint/no-var-requires
const mockNavigateHooks = jest.requireMock(
  '@/hooks/logic-hooks/navigate-hooks',
);
// eslint-disable-next-line @typescript-eslint/no-var-requires
const mockChatService = jest.requireMock('@/services/next-chat-service');

const mockHideCreateChatModal = jest.fn();
const mockNavigateToChat = jest.fn(() => jest.fn());

function wrapper({ children }: { children: React.ReactNode }) {
  return (
    <QueryClientProvider client={new QueryClient()}>
      {children}
    </QueryClientProvider>
  );
}

beforeEach(() => {
  jest.clearAllMocks();
  mockCommonHooks.useSetModalState.mockReturnValue({
    visible: true,
    hideModal: mockHideCreateChatModal,
    showModal: jest.fn(),
  });
  mockNavigateHooks.useNavigatePage.mockReturnValue({
    navigateToChat: mockNavigateToChat,
  });
});

describe('useCreateChatDialog', () => {
  it('navigates to the created chat after creation succeeds', async () => {
    mockChatService.default.createChat.mockResolvedValue({
      data: { code: 0, data: { id: 'new-chat-id' } },
    });

    const { result } = renderHook(() => useCreateChatDialog(), { wrapper });

    await act(async () => {
      await result.current.onCreateChatOk('New chat');
    });

    await waitFor(() => {
      expect(mockHideCreateChatModal).toHaveBeenCalledTimes(1);
    });
    expect(mockChatService.default.createChat).toHaveBeenCalledWith(
      expect.objectContaining({
        name: 'New chat',
        llm_id: mockDefaultLlmId,
        tenant_llm_id: mockDefaultLlmId,
      }),
    );
    expect(mockNavigateToChat).toHaveBeenCalledWith('new-chat-id');
    expect(mockNavigateToChat.mock.results[0].value).toHaveBeenCalledTimes(1);
  });

  it('keeps the dialog open and stays on the list when creation fails', async () => {
    mockChatService.default.createChat.mockResolvedValue({
      data: { code: 102, message: 'name exists' },
    });

    const { result } = renderHook(() => useCreateChatDialog(), { wrapper });

    await act(async () => {
      await result.current.onCreateChatOk('New chat');
    });

    expect(mockHideCreateChatModal).not.toHaveBeenCalled();
    expect(mockNavigateToChat).not.toHaveBeenCalled();
  });
});
