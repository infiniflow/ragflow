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

import { useContext } from 'react';
import { Navigate, Outlet } from 'react-router';

import { Routes } from '@/routes';
import { adminStorage } from '@/utils/authorization-util';
import { CurrentUserInfoContext } from './root-layout';

export default function AdminAuthorizedLayout() {
  const [{ userInfo }] = useContext(CurrentUserInfoContext);
  const isLoggedIn = !!adminStorage.getAuthorization() && userInfo;

  return isLoggedIn ? <Outlet /> : <Navigate to={Routes.Admin} />;
}
