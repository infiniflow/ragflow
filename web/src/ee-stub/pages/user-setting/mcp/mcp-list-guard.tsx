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

import { IMcpServer } from '@/interfaces/database/mcp';
import { ReactNode } from 'react';

type McpToolbarGuardProps = {
  mcpList: IMcpServer[];
  bulkManageButton: ReactNode;
  children: ReactNode;
};

type McpSelectionBarGuardProps = {
  mcpList: IMcpServer[];
  children: ReactNode;
};

type McpEmptyStateGuardProps = {
  mcpList: IMcpServer[];
  addButton: ReactNode;
  onClickAdd(): void;
  children: ReactNode;
};

/**
 * Enterprise seams for the MCP server list. Open source has no collaborator
 * permissions, so the toolbar, the bulk-selection bar and the empty state are
 * always available with every action.
 */
export function McpToolbarGuard({
  bulkManageButton,
  children,
}: McpToolbarGuardProps) {
  return (
    <>
      {bulkManageButton}
      {children}
    </>
  );
}

export function McpSelectionBarGuard({ children }: McpSelectionBarGuardProps) {
  return <>{children}</>;
}

export function McpEmptyStateGuard({
  addButton,
  onClickAdd,
  children,
}: McpEmptyStateGuardProps) {
  return (
    <div
      className="flex items-center justify-between border border-dashed border-border-button rounded-md p-10 cursor-pointer w-[590px]"
      onClick={onClickAdd}
    >
      {children}
      {addButton}
    </div>
  );
}
