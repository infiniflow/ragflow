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

import { useCallback } from 'react';

/**
 * Desktop session seam for `use-login-request`. Desktop has no login page and
 * owns a local workspace identity, so logout/login mutations are not shipped
 * in the desktop bundle. Server builds keep the real hooks through the alias
 * in vite.config.ts.
 */
export const useLogout = () => {
  const logout = useCallback(async () => 0, []);
  return { data: undefined, loading: false, logout };
};
