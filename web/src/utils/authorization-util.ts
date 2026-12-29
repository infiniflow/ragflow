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

import { IS_DESKTOP_BUILD } from '@/constants/build-target';
import { isDesktopRuntimeConfirmed } from '@/hooks/use-is-desktop';
import {
  AdminAuthorization,
  AdminToken,
  AdminUserInfo,
  Authorization,
  ThinkingLevel,
  Token,
  UserInfo,
} from '@/constants/authorization';
import { extraThinkingLevels } from '@/ee/hooks/use-thinking-levels';
import api from './api';
import { getSearchValue } from './common-util';

type CredentialKeys = {
  authorization: string;
  token: string;
  userInfo: string;
};

const UserCredentialKeys: CredentialKeys = {
  authorization: Authorization,
  token: Token,
  userInfo: UserInfo,
};

const AdminCredentialKeys: CredentialKeys = {
  authorization: AdminAuthorization,
  token: AdminToken,
  userInfo: AdminUserInfo,
};

type LoginCredentials = {
  authorization: string;
  token?: string;
  userInfo: string;
};

const createCredentialStorage = (keys: CredentialKeys) => ({
  getAuthorization: (): string =>
    localStorage.getItem(keys.authorization) ?? '',
  getUserInfoObject: () => {
    const userInfoStr = localStorage.getItem(keys.userInfo);
    return userInfoStr ? JSON.parse(userInfoStr) : null;
  },
  setAuthorization: (value: string) => {
    localStorage.setItem(keys.authorization, value);
  },
  saveLoginCredentials: (credentials: LoginCredentials) => {
    localStorage.setItem(keys.authorization, credentials.authorization);
    if (credentials.token === undefined) {
      localStorage.removeItem(keys.token);
    } else {
      localStorage.setItem(keys.token, credentials.token);
    }
    localStorage.setItem(keys.userInfo, credentials.userInfo);
  },
  removeAll: () => {
    Object.values(keys).forEach((key) => {
      localStorage.removeItem(key);
    });
  },
});

export type CredentialStorage = ReturnType<typeof createCredentialStorage>;

const storage = {
  ...createCredentialStorage(UserCredentialKeys),
  setLanguage: (lng: string) => {
    localStorage.setItem('lng', lng);
  },
  getLanguage: (): string => {
    return localStorage.getItem('lng') as string;
  },
  setThinkingLevel: (level: string) => {
    localStorage.setItem(ThinkingLevel, level);
  },
  // The selector offers the naive ('0') and react ('5') levels; the edition
  // overlay may add more (e.g. mode 8). A level persisted by a since-removed
  // option falls back to the naive default rather than reaching the request
  // as NaN.
  getThinkingLevel: (): string => {
    const level = localStorage.getItem(ThinkingLevel);
    if (
      level === '0' ||
      level === '5' ||
      extraThinkingLevels.has(level ?? '')
    ) {
      return level ?? '0';
    }
    return '0';
  },
};

export const adminStorage = createCredentialStorage(AdminCredentialKeys);

export const getAuthorization = () => {
  const auth = getSearchValue('auth');
  const authorization = auth ? 'Bearer ' + auth : storage.getAuthorization();

  return authorization;
};

export default storage;

const SsoLoginParam = 'sso_login';
const SsoAuthCookie = 'ragflow_auth';
const SsoIdentityTimeoutMs = 10_000;

/**
 * After an SSO callback redirect (`?sso_login=1`), replaces the stored credentials
 * with the access token the server set in the auth cookie and removes the marker
 * from the URL.
 */
function takeSsoAuthorization() {
  const url = new URL(window.location.href);
  if (!url.searchParams.has(SsoLoginParam)) {
    return;
  }
  url.searchParams.delete(SsoLoginParam);
  window.history.replaceState(
    window.history.state,
    '',
    `${url.pathname}${url.search}${url.hash}`,
  );
  const auth = document.cookie
    .split('; ')
    .find((cookie) => cookie.startsWith(`${SsoAuthCookie}=`))
    ?.slice(SsoAuthCookie.length + 1);
  if (!auth) {
    return;
  }
  storage.removeAll();
  storage.setAuthorization(decodeURIComponent(auth));
}

/** Stores the identity behind `authorization` unless another login replaced it. */
async function storeIdentity(authorization: string) {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), SsoIdentityTimeoutMs);
  try {
    const response = await fetch(api.userInfo, {
      headers: { [Authorization]: authorization },
      signal: controller.signal,
    });
    const { code, data } = await response.json();
    if (code === 0 && storage.getAuthorization() === authorization) {
      localStorage.setItem(
        UserInfo,
        JSON.stringify({
          avatar: data.avatar,
          name: data.nickname,
          email: data.email,
        }),
      );
    }
  } catch {
    // Without an identity, identity-scoped preferences stay disabled.
  } finally {
    clearTimeout(timeout);
  }
}

/**
 * Completes an SSO login on page load. The identity is also fetched when a
 * previous load stored an authorization but could not fetch its identity.
 */
export async function storeAuthorizationFromSsoLogin() {
  takeSsoAuthorization();
  const authorization = storage.getAuthorization();
  if (authorization && !localStorage.getItem(UserInfo)) {
    await storeIdentity(authorization);
  }
}

// Will not jump to the login page
export function redirectToLogin() {
  // During `npm run dev` IS_DESKTOP_BUILD can be false even while connected to a
  // desktop sidecar; never bounce a loopback desktop user to a non-existent
  // login page.
  if (IS_DESKTOP_BUILD || isDesktopRuntimeConfirmed()) return;
  window.location.href = location.origin + `/login`;
}
