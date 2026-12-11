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
import { useEnterpriseAuthRedirect } from '@/ee/hooks/auth-hooks-private';
import authorizationUtil, {
  type CredentialStorage,
} from '@/utils/authorization-util';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useSearchParams } from 'react-router';

export const useAuth = (
  credentialStorage: CredentialStorage = authorizationUtil,
) => {
  const redirectUrl = useEnterpriseAuthRedirect();

  const [isLogin, setIsLogin] = useState<Nullable<boolean>>(null);

  useEffect(() => {
    setIsLogin(!!credentialStorage.getAuthorization());
  }, [credentialStorage]);

  return { isLogin, redirectUrl };
};

enum OAuthLoginError {
  Cancelled = 'sso_cancelled',
  SessionExpired = 'sso_session_expired',
  NotPermitted = 'sso_not_permitted',
}

const OAuthLoginErrorMessageKeys: Record<string, string> = {
  [OAuthLoginError.Cancelled]: 'login.ssoCancelled',
  [OAuthLoginError.SessionExpired]: 'login.ssoSessionExpired',
  [OAuthLoginError.NotPermitted]: 'login.ssoNotPermitted',
};

/** Shows the localized message for the `?error=` code an SSO callback redirect carries and removes it from the URL. */
export const useOAuthLoginError = () => {
  const { t } = useTranslation();
  const [searchParams, setSearchParams] = useSearchParams();
  const error = searchParams.get('error');

  useEffect(() => {
    if (!error) {
      return;
    }
    message.error(t(OAuthLoginErrorMessageKeys[error] ?? 'login.ssoFailed'));
    const next = new URLSearchParams(searchParams);
    next.delete('error');
    setSearchParams(next, { replace: true });
  }, [error, searchParams, setSearchParams, t]);
};
