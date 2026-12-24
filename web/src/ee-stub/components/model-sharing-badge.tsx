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

import type { ReactNode } from 'react';

type ModelSharingBadgeProps = {
  tenantName?: string;
  tenantId?: string;
  currentTenantId?: string;
  userId?: string;
  nickname?: string;
  currentUserId?: string;
};

/** Keeps the community model selector's tenant label unchanged. */
export function ModelSharingBadge({
  tenantName,
  tenantId,
  currentTenantId,
}: ModelSharingBadgeProps): ReactNode {
  if (!tenantName || tenantId === currentTenantId) return null;

  return (
    <span className="text-text-secondary bg-bg-card rounded-sm px-1 truncate flex-shrink-0">
      {tenantName}
    </span>
  );
}
