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

/**
 * Enterprise seam for the MCP bulk-selection availability. Open source has no
 * collaborator permissions, so a selection never has to be exited because the
 * operator lost owner access.
 */
export function useExitMcpSelectionWithoutOwner(
  _mcpList: IMcpServer[],
  _isSelectionMode: boolean,
  _exitSelectionMode: () => void,
) {
  void _mcpList;
  void _isSelectionMode;
  void _exitSelectionMode;
}
