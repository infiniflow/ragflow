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

import { ReactNode } from 'react';

type SearchDropdownGuardProps = {
  resourceId: string;
  canManage: boolean;
  showPrivilegeModal(): void;
  manageItems: ReactNode;
  deleteItems: ReactNode;
};

export function useCanManageSearch(
  _operatorPermission = 0,
  _tenantId?: string,
) {
  void _tenantId;
  return true;
}

/**
 * Enterprise seam for the search-app dropdown. Open source has no collaborator
 * permissions, so every action the shared file provides is rendered as-is.
 */
export function SearchDropdownGuard({
  manageItems,
  deleteItems,
}: SearchDropdownGuardProps) {
  return (
    <>
      {manageItems}
      {deleteItems}
    </>
  );
}
