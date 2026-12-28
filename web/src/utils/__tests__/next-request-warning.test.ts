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

import nextRequest from '@/utils/next-request';
import notification from '@/utils/notification';

jest.mock('@/utils/notification', () => ({
  __esModule: true,
  default: {
    success: jest.fn(),
    error: jest.fn(),
    warning: jest.fn(),
    info: jest.fn(),
  },
}));

const mockNotification = jest.mocked(notification);

const respondWith =
  (body: { code: number; message?: string }) =>
  (config: Record<string, unknown>) =>
    Promise.resolve({
      data: body,
      status: 200,
      statusText: 'OK',
      headers: {},
      config,
    });

describe('next-request response interceptor', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('shows a warning toast for code 999', async () => {
    await nextRequest.request({
      url: '/api/v1/test',
      adapter: respondWith({
        code: 999,
        message: 'Some items were skipped.',
      }) as never,
    });

    expect(mockNotification.warning).toHaveBeenCalledWith(
      expect.objectContaining({ description: 'Some items were skipped.' }),
    );
    expect(mockNotification.error).not.toHaveBeenCalled();
  });

  it('suppresses the warning when skipGlobalErrorNotification is set', async () => {
    await nextRequest.request({
      url: '/api/v1/test',
      skipGlobalErrorNotification: true,
      adapter: respondWith({
        code: 999,
        message: 'Some items were skipped.',
      }) as never,
    } as never);

    expect(mockNotification.warning).not.toHaveBeenCalled();
    expect(mockNotification.error).not.toHaveBeenCalled();
  });

  it('still shows an error toast for other non-zero codes', async () => {
    await nextRequest.request({
      url: '/api/v1/test',
      adapter: respondWith({ code: 500, message: 'Server broke' }) as never,
    });

    expect(mockNotification.error).toHaveBeenCalledWith(
      expect.objectContaining({ description: 'Server broke' }),
    );
    expect(mockNotification.warning).not.toHaveBeenCalled();
  });
});
