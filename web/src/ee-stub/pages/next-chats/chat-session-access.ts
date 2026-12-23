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

import { IDialog } from '@/interfaces/database/chat';

export function useCanCreateChat() {
  return true;
}

export function useChatSessionAccess(
  _chat: Pick<IDialog, 'tenant_id' | 'operator_permission'> | undefined,
  _currentUserId: string | undefined,
  _sessionOwnerId?: string,
  _isNew = false,
) {
  return {
    canRead: true,
    canCreateSession: true,
    canAccessChatSettings: true,
    canWriteAll: true,
    canManageAll: true,
    canManageAllSessions: true,
    canDeleteChat: true,
    canShareChat: true,
    canSend: true,
    canDeleteOwnSession: true,
    canDeleteMessages: true,
    canFeedback: true,
  };
}
