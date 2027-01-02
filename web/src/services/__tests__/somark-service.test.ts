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

import { fetchSoMarkUsage, pollSoMarkSignIn } from '@/services/somark-service';
import notification from '@/utils/notification';

jest.mock('@/utils/notification', () => ({
  __esModule: true,
  default: { error: jest.fn() },
}));
jest.mock('@/utils/authorization-util', () => ({
  __esModule: true,
  default: { removeAll: jest.fn() },
  getAuthorization: () => '',
  redirectToLogin: jest.fn(),
}));

// jsdom has no Response.
const answer = async (status: number, body: string) => {
  const response = {
    status,
    json: async () => JSON.parse(body),
    text: async () => body,
    clone: () => response,
  };
  return response;
};
const mockFetch = jest.fn();

describe('requests whose callers show the errors', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    window.fetch = mockFetch;
  });

  it.each([
    [
      'no network',
      () => Promise.reject(new TypeError('Failed to fetch')),
      { code: 500 },
    ],
    ['a page of a proxy', () => answer(502, '<html></html>'), { code: 500 }],
    [
      'an error status',
      () => answer(403, '{"code":108,"message":"no access"}'),
      { code: 108, message: 'no access' },
    ],
  ])('reports %s without a notification', async (_, fetched, expected) => {
    mockFetch.mockImplementation(fetched);
    expect((await fetchSoMarkUsage('SoMark', 'docs')).data).toEqual(expected);
    expect((await pollSoMarkSignIn({ flow_id: 'f1' })).data).toEqual(expected);
    expect(notification.error).not.toHaveBeenCalled();
  });

  it('leaves an ended session to the shared client', async () => {
    mockFetch.mockImplementation(() => answer(401, '{"message":"expired"}'));
    const { data } = await fetchSoMarkUsage('SoMark', 'docs');
    expect(data.code).toBe(401);
    expect(notification.error).toHaveBeenCalledTimes(1);
  });
});
