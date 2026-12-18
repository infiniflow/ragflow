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

import { createContext, Dispatch, SetStateAction, useState } from 'react';
import { Outlet } from 'react-router';

import type { IUserInfo } from '@/interfaces/database/user-setting';
import { adminStorage } from '@/utils/authorization-util';

type LocalStoragePersistedUserInfo = {
  avatar: unknown;
  name: string;
  email: string;
};

export type CurrentUserInfo =
  | {
      userInfo: null;
      source: null;
    }
  | {
      userInfo: AdminService.LoginData | IUserInfo;
      source: 'serverRequest';
    }
  | {
      userInfo: LocalStoragePersistedUserInfo;
      source: 'localStorage';
    };

const getLocalStorageUserInfo = (): CurrentUserInfo => {
  const userInfo = adminStorage.getUserInfoObject();

  return userInfo
    ? {
        userInfo: userInfo,
        source: 'localStorage',
      }
    : {
        userInfo: null,
        source: null,
      };
};

export const CurrentUserInfoContext = createContext<
  [CurrentUserInfo, Dispatch<SetStateAction<CurrentUserInfo>>]
>([getLocalStorageUserInfo(), () => {}]);

const AdminRootLayout = () => {
  const userInfoCtx = useState<CurrentUserInfo>(getLocalStorageUserInfo());

  return (
    <CurrentUserInfoContext.Provider value={userInfoCtx}>
      <Outlet context={userInfoCtx} />
    </CurrentUserInfoContext.Provider>
  );
};

export default AdminRootLayout;
