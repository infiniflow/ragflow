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
import { useShowDeleteConfirm } from '@/hooks/common-hooks';
import {
  useCreateSystemToken,
  useFetchManualSystemTokenList,
  useFetchSystemTokenList,
  useRemoveSystemToken,
} from '@/hooks/use-user-setting-request';
import { useOperateApiKey } from './hooks';

jest.mock('@/hooks/use-user-setting-request', () => ({
  useCreateSystemToken: jest.fn(),
  useFetchManualSystemTokenList: jest.fn(),
  useFetchSystemTokenList: jest.fn(),
  useRemoveSystemToken: jest.fn(),
}));
jest.mock('@/hooks/common-hooks', () => ({
  useSetModalState: jest.fn(),
  useShowDeleteConfirm: jest.fn(),
  useTranslate: () => ({ t: (key: string) => key }),
}));

describe('useOperateApiKey', () => {
  const createToken = jest.fn();
  const removeToken = jest.fn();
  const showDeleteConfirm = jest.fn();

  beforeEach(() => {
    jest.clearAllMocks();
    createToken.mockResolvedValue({
      key_id: 'key-1',
      token: 'ragflow-full-created-token',
    });
    removeToken.mockResolvedValue(0);
    jest
      .mocked(useRemoveSystemToken)
      .mockReturnValue({ removeToken, loading: false } as never);
    jest
      .mocked(useCreateSystemToken)
      .mockReturnValue({ createToken, loading: false } as never);
    jest.mocked(useFetchSystemTokenList).mockReturnValue({
      data: [],
      loading: false,
      refetch: jest.fn(),
    } as never);
    jest.mocked(useFetchManualSystemTokenList).mockReturnValue({
      data: undefined,
      loading: false,
      fetchSystemTokenList: jest.fn(),
    } as never);
    jest.mocked(useShowDeleteConfirm).mockReturnValue(showDeleteConfirm);
  });

  it('keeps the full token returned by the create response', async () => {
    const { result } = renderHook(() =>
      useOperateApiKey('dialog_id', 'dialog-1'),
    );

    await act(async () => {
      await result.current.createToken();
    });

    expect(createToken).toHaveBeenCalledWith({ dialog_id: 'dialog-1' });
    expect(result.current.createdToken).toBe('ragflow-full-created-token');
  });

  it('deletes the selected row by its key_id', async () => {
    showDeleteConfirm.mockImplementation(
      ({ onOk }: { onOk: () => Promise<unknown> }) => {
        void onOk();
      },
    );
    const { result } = renderHook(() => useOperateApiKey('dialog_id'));

    act(() => {
      result.current.removeToken('key-1');
    });

    expect(showDeleteConfirm).toHaveBeenCalledTimes(1);
    expect(removeToken).toHaveBeenCalledWith('key-1');
  });

  it('clears the created token only after deleting its key', async () => {
    showDeleteConfirm.mockImplementation(
      ({ onOk }: { onOk: () => Promise<unknown> }) => {
        void onOk();
      },
    );
    const { result } = renderHook(() => useOperateApiKey('dialog_id'));

    await act(async () => {
      await result.current.createToken();
    });
    expect(result.current.createdToken).toBe('ragflow-full-created-token');

    await act(async () => {
      result.current.removeToken('other-key');
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(result.current.createdToken).toBe('ragflow-full-created-token');

    await act(async () => {
      result.current.removeToken('key-1');
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(result.current.createdToken).toBe('');
  });
});
