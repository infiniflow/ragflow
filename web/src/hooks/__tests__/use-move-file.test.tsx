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

import message from '@/components/ui/message';
import fileManagerService from '@/services/file-manager-service';
import notification from '@/utils/notification';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderHook } from '@testing-library/react';
import React from 'react';

import { useMoveFile } from '../use-file-request';

jest.mock('@/services/file-manager-service', () => ({
  __esModule: true,
  default: { moveFile: jest.fn() },
}));
jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { success: jest.fn() },
}));
jest.mock('@/utils/notification', () => ({
  __esModule: true,
  default: { warning: jest.fn() },
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('@/utils/request', () => ({}));
jest.mock('@/utils/file-util', () => ({}));
jest.mock('@/hooks/logic-hooks', () => ({}));
jest.mock('@/hooks/route-hook', () => ({}));
jest.mock('react-router', () => ({}));

function renderMove() {
  const client = new QueryClient();
  const invalidate = jest.spyOn(client, 'invalidateQueries');
  const { result } = renderHook(useMoveFile, {
    wrapper: ({ children }) =>
      React.createElement(QueryClientProvider, { client }, children),
  });
  return { moveFile: result.current.moveFile, invalidate };
}

describe('useMoveFile', () => {
  const params = { src_file_ids: ['a'], dest_file_id: 'dest' };
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('warns once and still refreshes the list when the old copy may remain', async () => {
    jest.mocked(fileManagerService.moveFile).mockResolvedValue({
      data: {
        code: 0,
        message: 'Move committed',
        data: { source_cleanup_incomplete: true },
      },
    });
    const { moveFile, invalidate } = renderMove();

    await expect(moveFile(params)).resolves.toBe(0);
    expect(notification.warning).toHaveBeenCalledTimes(1);
    expect(notification.warning).toHaveBeenCalledWith(
      expect.objectContaining({ message: 'message.moveCleanupIncomplete' }),
    );
    expect(message.success).not.toHaveBeenCalled();
    expect(invalidate).toHaveBeenCalledTimes(1);
  });

  it('keeps the normal success notice when no cleanup warning is present', async () => {
    jest
      .mocked(fileManagerService.moveFile)
      .mockResolvedValue({ data: { code: 0, message: 'Success' } });
    const { moveFile, invalidate } = renderMove();

    await expect(moveFile(params)).resolves.toBe(0);
    expect(message.success).toHaveBeenCalledWith('message.operated');
    expect(notification.warning).not.toHaveBeenCalled();
    expect(invalidate).toHaveBeenCalledTimes(1);
  });

  it('leaves a refused move to the request error handler', async () => {
    jest
      .mocked(fileManagerService.moveFile)
      .mockResolvedValue({ data: { code: 403 } });
    const { moveFile } = renderMove();

    await expect(moveFile(params)).resolves.toBe(403);
    expect(message.success).not.toHaveBeenCalled();
    expect(notification.warning).not.toHaveBeenCalled();
  });
});
