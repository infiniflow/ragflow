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
import { MemoryRouter, Route, Routes, useLocation } from 'react-router';
import { LogTabs } from '../dataset-common';
import { useFetchFileLogList } from '../hook';

const mockListLogs = jest.fn();

jest.mock('@/services/knowledge-service', () => ({
  getKnowledgeBasicInfo: jest.fn(),
  listDataPipelineLogDocument: (...args: unknown[]) => mockListLogs(...args),
}));

const renderLogList = (search: string) => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const wrapper = ({ children }: React.PropsWithChildren) => (
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`/dataset/dataset-1${search}`]}>
        <Routes>
          <Route path="/dataset/:id" element={children} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>
  );
  return renderHook(
    () => ({ logs: useFetchFileLogList(), location: useLocation() }),
    { wrapper },
  );
};

describe('useFetchFileLogList', () => {
  beforeEach(() => {
    mockListLogs.mockReset();
    mockListLogs.mockResolvedValue({ data: { data: { logs: [], total: 0 } } });
  });

  it('opens another log tab on its first page and keeps the page size', async () => {
    const { result } = renderLogList('?page=2&size=20');
    await waitFor(() =>
      expect(mockListLogs).toHaveBeenLastCalledWith(
        'dataset-1',
        expect.objectContaining({ page: 2, log_type: LogTabs.FILE_LOGS }),
      ),
    );

    act(() => result.current.logs.setActive(LogTabs.DATASET_LOGS));

    await waitFor(() =>
      expect(mockListLogs).toHaveBeenLastCalledWith(
        'dataset-1',
        expect.objectContaining({
          page: 1,
          page_size: 20,
          log_type: LogTabs.DATASET_LOGS,
        }),
      ),
    );
    expect(result.current.location.search).toBe('?page=1&size=20&type=dataset');
  });

  it('keeps the page when the open tab is chosen again', async () => {
    const { result } = renderLogList('?page=2&size=20');

    act(() => result.current.logs.setActive(LogTabs.FILE_LOGS));

    expect(result.current.location.search).toBe('?page=2&size=20');
  });
});
