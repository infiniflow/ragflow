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

import { HomeCard } from '@/components/home-card';
import { SharedBadge } from '@/components/shared-badge';
import { Checkbox } from '@/components/ui/checkbox';
import { McpSelectionGuard } from '@/ee/pages/user-setting/mcp/mcp-selection-guard';
import { IMcpServer } from '@/interfaces/database/mcp';
import { isPlainObject } from 'lodash';
import { MouseEventHandler, useCallback, useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { McpOperation } from './mcp-operation';
import { UseBulkOperateMCPReturnType } from './use-bulk-operate-mcp';
import { UseEditMcpReturnType } from './use-edit-mcp';

export type McpCardProps = {
  data: IMcpServer;
  isSelectionMode: boolean;
} & Pick<UseBulkOperateMCPReturnType, 'handleSelectChange' | 'selectedList'> &
  Pick<UseEditMcpReturnType, 'showEditModal'> & {
    showPrivilegeModal(): void;
  };

export function McpCard({
  data,
  selectedList,
  handleSelectChange,
  showEditModal,
  showPrivilegeModal,
  isSelectionMode,
}: McpCardProps) {
  const { t } = useTranslation();
  const toolLength = useMemo(() => {
    const tools = data.variables?.tools;
    if (isPlainObject(tools)) {
      return Object.keys(tools || {}).length;
    }
    return 0;
  }, [data.variables?.tools]);

  const handleCheckedChange = useCallback(
    (checked: boolean) => {
      if (typeof checked === 'boolean') {
        handleSelectChange(data.id, checked);
      }
    },
    [data.id, handleSelectChange],
  );

  const handleCheckboxClick: MouseEventHandler<HTMLButtonElement> = useCallback(
    (e) => {
      e.stopPropagation();
    },
    [],
  );

  return (
    <HomeCard
      data={{
        name: data.name,
        description: `${toolLength} ${t('mcp.cachedTools')}`,
        update_time: data.update_time ?? data.update_date,
      }}
      moreDropdown={
        isSelectionMode ? (
          <McpSelectionGuard mcp={data}>
            <Checkbox
              checked={selectedList.includes(data.id)}
              onCheckedChange={handleCheckedChange}
              onClick={handleCheckboxClick}
            />
          </McpSelectionGuard>
        ) : (
          <McpOperation
            mcp={data}
            showEditModal={showEditModal}
            showPrivilegeModal={showPrivilegeModal}
          />
        )
      }
      sharedBadge={
        <SharedBadge userId={data?.user_id} ownerNickname={data?.nickname}>
          {data?.nickname}
        </SharedBadge>
      }
    />
  );
}
