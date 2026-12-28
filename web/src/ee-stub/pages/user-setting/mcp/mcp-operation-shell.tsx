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
import { UseEditMcpReturnType } from '@/pages/user-setting/mcp/use-edit-mcp';
import { PropsWithChildren } from 'react';

export type McpOperationShellProps = PropsWithChildren<
  { mcp: IMcpServer } & Pick<UseEditMcpReturnType, 'showEditModal'> & {
      showPrivilegeModal(): void;
    }
>;

/**
 * Enterprise seam for the MCP server card actions. Open source renders the
 * upstream hover controls unchanged.
 */
export function McpOperationShell({ children }: McpOperationShellProps) {
  return <>{children}</>;
}
