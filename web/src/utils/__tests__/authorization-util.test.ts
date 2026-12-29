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

import { Authorization, Token, UserInfo } from '@/constants/authorization';
import { storeAuthorizationFromSsoLogin } from '../authorization-util';

describe('storeAuthorizationFromSsoLogin', () => {
  beforeEach(() => {
    localStorage.clear();
    document.cookie = 'ragflow_auth=sso-token; path=/';
  });

  afterEach(() => {
    jest.restoreAllMocks();
    document.cookie = 'ragflow_auth=; path=/; max-age=0';
    window.history.replaceState(null, '', '/');
  });

  it('replaces the credentials with the auth cookie and the signed-in identity after an SSO redirect', async () => {
    window.history.replaceState(null, '', '/?sso_login=1&keep=1');
    localStorage.setItem(Token, 'previous-token');
    localStorage.setItem(
      UserInfo,
      JSON.stringify({ email: 'previous@example.com' }),
    );
    const fetchMock = jest.fn().mockResolvedValue({
      json: async () => ({
        code: 0,
        data: { email: 'sso@example.com', nickname: 'SSO', avatar: 'a.png' },
      }),
    });
    global.fetch = fetchMock as unknown as typeof fetch;

    await storeAuthorizationFromSsoLogin();

    expect(localStorage.getItem(Authorization)).toBe('sso-token');
    expect(localStorage.getItem(Token)).toBeNull();
    expect(JSON.parse(localStorage.getItem(UserInfo)!)).toEqual({
      avatar: 'a.png',
      name: 'SSO',
      email: 'sso@example.com',
    });
    expect(fetchMock).toHaveBeenCalledWith('/api/v1/users/me', {
      headers: { [Authorization]: 'sso-token' },
      signal: expect.any(AbortSignal),
    });
    expect(window.location.search).toBe('?keep=1');
  });

  it('drops a previous identity when the signed-in identity cannot be fetched', async () => {
    window.history.replaceState(null, '', '/?sso_login=1');
    localStorage.setItem(
      UserInfo,
      JSON.stringify({ email: 'previous@example.com' }),
    );
    global.fetch = jest
      .fn()
      .mockRejectedValue(new Error('offline')) as unknown as typeof fetch;

    await storeAuthorizationFromSsoLogin();

    expect(localStorage.getItem(Authorization)).toBe('sso-token');
    expect(localStorage.getItem(UserInfo)).toBeNull();
  });

  it('fetches a missing identity again on the next load', async () => {
    localStorage.setItem(Authorization, 'sso-token');
    const fetchMock = jest.fn().mockResolvedValue({
      json: async () => ({ code: 0, data: { email: 'sso@example.com' } }),
    });
    global.fetch = fetchMock as unknown as typeof fetch;

    await storeAuthorizationFromSsoLogin();
    await storeAuthorizationFromSsoLogin();

    expect(JSON.parse(localStorage.getItem(UserInfo)!).email).toBe(
      'sso@example.com',
    );
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('skips the identity when another login replaced the authorization meanwhile', async () => {
    window.history.replaceState(null, '', '/?sso_login=1');
    global.fetch = jest.fn().mockImplementation(async () => {
      localStorage.setItem(Authorization, 'newer-token');
      return {
        json: async () => ({ code: 0, data: { email: 'sso@example.com' } }),
      };
    }) as unknown as typeof fetch;

    await storeAuthorizationFromSsoLogin();

    expect(localStorage.getItem(Authorization)).toBe('newer-token');
    expect(localStorage.getItem(UserInfo)).toBeNull();
  });

  it('settles when the identity lookup stalls', async () => {
    jest.useFakeTimers();
    window.history.replaceState(null, '', '/?sso_login=1');
    global.fetch = jest.fn(
      (_url: string, init: RequestInit) =>
        new Promise((_resolve, reject) =>
          init.signal!.addEventListener('abort', () =>
            reject(init.signal!.reason),
          ),
        ),
    ) as unknown as typeof fetch;

    const pending = storeAuthorizationFromSsoLogin();
    jest.advanceTimersByTime(10_000);
    await pending;
    jest.useRealTimers();

    expect(localStorage.getItem(Authorization)).toBe('sso-token');
    expect(localStorage.getItem(UserInfo)).toBeNull();
  });

  it('ignores the cookie and an auth parameter without the marker', async () => {
    window.history.replaceState(null, '', '/search/share?auth=beta-token');

    await storeAuthorizationFromSsoLogin();

    expect(localStorage.getItem(Authorization)).toBeNull();
    expect(window.location.search).toBe('?auth=beta-token');
  });
});
