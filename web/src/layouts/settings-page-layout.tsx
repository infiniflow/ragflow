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

import { Outlet } from 'react-router';

// Hosts the settings pages that live under the global sidebar
// (Integrations children and Team). Full-height flex column so pages
// with their own inner sidebars or `flex-1 h-0` card bodies stretch
// and scroll correctly. PageFrame normally owns right/bottom spacing;
// this layout owns all four sides, so suppress its duplicate padding.
export default function SettingsPageLayout() {
  return (
    <div className="flex size-full min-w-0 flex-col p-2.5 [&>*]:min-h-0 [&>.page-frame]:pr-0 [&>.page-frame]:pb-0">
      <Outlet />
    </div>
  );
}
