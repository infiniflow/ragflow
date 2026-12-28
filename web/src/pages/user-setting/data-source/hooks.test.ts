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

jest.mock('react-router', () => ({
  useParams: jest.fn(() => ({})),
  useSearchParams: jest.fn(() => [new URLSearchParams(''), () => {}]),
}));

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { success: jest.fn(), error: jest.fn() },
}));

jest.mock('@/services/data-source-service', () => ({
  __esModule: true,
  default: {
    dataSourceList: jest.fn(),
    dataSourceUpdate: jest.fn(),
  },
  dataSourceRebuild: jest.fn(),
  dataSourceUpdate: jest.fn(),
  deleteDataSource: jest.fn(),
  featchDataSourceDetail: jest.fn(),
  getDataSourceLogs: jest.fn(),
  testDataSource: jest.fn(),
}));

jest.mock('i18next', () => ({
  t: jest.fn((key: string) => key),
}));

jest.mock('@tanstack/react-query', () => ({
  useQuery: jest.fn(),
  useQueryClient: jest.fn(() => ({})),
}));

jest.mock('@/hooks/logic-hooks', () => ({
  useGetPaginationWithRouter: jest.fn(),
}));

jest.mock('@/hooks/common-hooks', () => ({
  useSetModalState: jest.fn(),
}));

jest.mock('./constant', () => ({
  DataSourceKey: {},
  useDataSourceInfo: jest.fn(() => ({})),
}));

import { testDataSource } from '@/services/data-source-service';
import { useQuery } from '@tanstack/react-query';
import { useDataSourceInfo } from './constant';
import { useListDataSource, useTestDataSource } from './hooks';

const mockTest = jest.mocked(testDataSource);

const baseFields = [
  { name: 'id', label: 'Id', type: 'text', hidden: true },
  { name: 'name', label: 'Name', type: 'text', required: true },
  { name: 'source', label: 'Source', type: 'text', required: true },
];

describe('useTestDataSource', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('does not run Test Connection when connector validation fails', async () => {
    const formRef = {
      current: {
        getFilteredValues: () => ({ id: '1', name: '', source: 'mysql' }),
        trigger: jest.fn().mockResolvedValue(false),
      },
    };
    const { result } = renderHook(() =>
      useTestDataSource(formRef as never, undefined, baseFields as never),
    );

    await act(async () => {
      await result.current.handleTest();
    });

    // Test connection validates connector fields (source/config), not the
    // display name — the name/id fields are intentionally excluded (#18495).
    expect(formRef.current.trigger).toHaveBeenCalledWith(
      expect.arrayContaining(['source']),
    );
    expect(mockTest).not.toHaveBeenCalled();
  });

  it('runs Test Connection when the required fields are valid', async () => {
    mockTest.mockResolvedValue({ data: { code: 0 } } as never);
    const formRef = {
      current: {
        getFilteredValues: () => ({ id: '1', name: 'conn', source: 'mysql' }),
        trigger: jest.fn().mockResolvedValue(true),
      },
    };
    const { result } = renderHook(() =>
      useTestDataSource(formRef as never, undefined, baseFields as never),
    );

    await act(async () => {
      await result.current.handleTest();
    });

    expect(formRef.current.trigger).toHaveBeenCalledWith(
      expect.arrayContaining(['source']),
    );
    expect(mockTest).toHaveBeenCalledWith('1', {
      source: 'mysql',
      config: {},
    });
  });
});

describe('useListDataSource', () => {
  it('keeps stored connections visible when their source metadata is unavailable', () => {
    const connection = {
      id: 'legacy-connection',
      name: 'Existing connection',
      source: 'retired_source',
    };
    jest.mocked(useQuery).mockReturnValue({
      data: [connection],
      isFetching: false,
    } as never);
    jest.mocked(useDataSourceInfo).mockReturnValue({
      dataSourceInfo: {},
    } as never);

    const { result } = renderHook(() => useListDataSource());

    expect(result.current.categorizedList).toEqual([
      {
        id: 'retired_source',
        name: 'retired_source',
        description: '',
        icon: null,
        list: [connection],
      },
    ]);
  });
});
