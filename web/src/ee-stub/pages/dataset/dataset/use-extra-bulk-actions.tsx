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

import { ShowPrivilegeModalReturnType } from '@/ee/pages/dataset/dataset/use-show-privilege-dialog';
import { ReactNode } from 'react';

export type BulkOperationAction = {
  id: string;
  label: string;
  icon: ReactNode;
  onClick?: () => void;
};

/**
 * Enterprise seam for dataset bulk-operation entries. Open source has no
 * collaborator permissions, so no extra entry is appended.
 */
export function useExtraBulkActions(
  _handShowPrivilegeModal: ShowPrivilegeModalReturnType['handShowPrivilegeModal'],
  _selectedRowKeys: string[],
): BulkOperationAction[] {
  void _handShowPrivilegeModal;
  void _selectedRowKeys;
  return [];
}
