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
import { MoreButton } from '@/components/more-button';
import { SharedBadge } from '@/components/shared-badge';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import { IDialog } from '@/interfaces/database/chat';
import { useSidebarCollapse } from '@/layouts/components/app-sidebar/use-sidebar-collapse';
import { useCallback } from 'react';
import { ChatDropdown } from './chat-dropdown';
import { useRenameChat } from './hooks/use-rename-chat';

export type IProps = {
  data: IDialog;
  showPrivilegeModal(): void;
} & Pick<ReturnType<typeof useRenameChat>, 'showChatRenameModal'>;

export function ChatCard({
  data,
  showChatRenameModal,
  showPrivilegeModal,
}: IProps) {
  const { navigateToChat } = useNavigatePage();
  const { setCollapsed: setPrimarySidebarCollapsed } = useSidebarCollapse();

  const handleCardClick = useCallback(() => {
    setPrimarySidebarCollapsed(true);
    navigateToChat(data.id)();
  }, [data.id, navigateToChat, setPrimarySidebarCollapsed]);

  return (
    <HomeCard
      data={{
        name: data.name,
        description: data.description,
        avatar: data.icon,
        update_time: data.update_time,
      }}
      moreDropdown={
        <ChatDropdown
          chat={data}
          showChatRenameModal={showChatRenameModal}
          showPrivilegeModal={showPrivilegeModal}
        >
          <MoreButton></MoreButton>
        </ChatDropdown>
      }
      sharedBadge={
        <SharedBadge userId={data.user_id} ownerNickname={data.nickname}>
          {data.nickname}
        </SharedBadge>
      }
      onClick={handleCardClick}
    />
  );
}
