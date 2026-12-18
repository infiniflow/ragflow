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
import { useRenameSearch } from './hooks';

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { success: jest.fn(), error: jest.fn() },
}));
jest.mock('@/hooks/common-hooks', () => ({
  useSetModalState: jest.fn(),
}));
jest.mock('@/hooks/logic-hooks/navigate-hooks', () => ({
  useNavigatePage: jest.fn(),
}));
jest.mock('@/services/search-service', () => ({
  __esModule: true,
  default: {
    createSearch: jest.fn(),
    getSearchDetail: jest.fn(),
    updateSearchSetting: jest.fn(),
  },
}));

// eslint-disable-next-line @typescript-eslint/no-var-requires
const mockCommonHooks = jest.requireMock('@/hooks/common-hooks');
// eslint-disable-next-line @typescript-eslint/no-var-requires
const mockNavigateHooks = jest.requireMock(
  '@/hooks/logic-hooks/navigate-hooks',
);
// eslint-disable-next-line @typescript-eslint/no-var-requires
const mockSearchService = jest.requireMock('@/services/search-service').default;

const mockHideCreateModal = jest.fn();
const mockNavigate = jest.fn();
const mockNavigateToSearch = jest.fn(() => mockNavigate);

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
    hideModal: mockHideCreateModal,
    showModal: jest.fn(),
  });
  mockNavigateHooks.useNavigatePage.mockReturnValue({
    navigateToSearch: mockNavigateToSearch,
  });
  mockSearchService.createSearch.mockResolvedValue({
    data: { code: 0, data: { search_id: 'new-search-id' } },
  });
  mockSearchService.getSearchDetail.mockResolvedValue({
    data: { code: 0, data: { id: 'search-1', name: 'Old' } },
  });
  mockSearchService.updateSearchSetting.mockResolvedValue({
    data: { code: 0 },
  });
});

describe('useRenameSearch', () => {
  it('navigates to the created search app after creation succeeds', async () => {
    const { result } = renderHook(() => useRenameSearch(), { wrapper });

    await act(async () => {
      await result.current.onSearchRenameOk('New search');
    });

    await waitFor(() => {
      expect(mockHideCreateModal).toHaveBeenCalledTimes(1);
    });
    expect(mockSearchService.createSearch).toHaveBeenCalledWith({
      name: 'New search',
    });
    expect(mockNavigateToSearch).toHaveBeenCalledWith('new-search-id');
    expect(mockNavigate).toHaveBeenCalledTimes(1);
  });

  it('keeps the dialog open and stays on the list when creation fails', async () => {
    mockSearchService.createSearch.mockRejectedValue(new Error('boom'));

    const { result } = renderHook(() => useRenameSearch(), { wrapper });

    await act(async () => {
      await result.current.onSearchRenameOk('New search');
    });

    await waitFor(() => {
      expect(result.current.searchRenameLoading).toBe(false);
    });
    expect(mockHideCreateModal).not.toHaveBeenCalled();
    expect(mockNavigateToSearch).not.toHaveBeenCalled();
  });

  it('renames an existing search app in place instead of navigating', async () => {
    const { result } = renderHook(() => useRenameSearch(), { wrapper });

    act(() => {
      result.current.showSearchRenameModal({
        id: 'search-1',
        name: 'Old',
      } as never);
    });
    await act(async () => {
      await result.current.onSearchRenameOk('Renamed');
    });

    await waitFor(() => {
      expect(mockSearchService.updateSearchSetting).toHaveBeenCalledTimes(1);
    });
    expect(mockSearchService.createSearch).not.toHaveBeenCalled();
    expect(mockNavigateToSearch).not.toHaveBeenCalled();
  });
});
