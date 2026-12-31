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

import { ConfirmDeleteDialog } from '@/components/confirm-delete-dialog';
import { ConversationList } from '@/components/conversation-list';
import {
  CollapsibleSecondarySidebar,
  SecondarySidebar,
  SecondarySidebarMenu,
  type SecondarySidebarMenuItem,
} from '@/components/secondary-sidebar';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { TruncatedText } from '@/components/truncated-text';
import { SearchInput } from '@/components/ui/input';
import { Separator } from '@/components/ui/separator';
import { ChatSessionSource } from '@/constants/chat';
import { useChatSessionAccess } from '@/ee/pages/next-chats/chat-session-access';
import {
  useFetchChat,
  useGetChatSearchParams,
  useRemoveSessions,
} from '@/hooks/use-chat-request';
import { useDetailSidebarNavigation } from '@/hooks/logic-hooks/navigate-hooks';
import { useFetchUserInfo } from '@/hooks/use-user-setting-request';
import { IConversation } from '@/interfaces/database/chat';
import { useChatSidebarCollapse } from '@/hooks/use-chat-sidebar-collapse';
import { useSidebarCollapse } from '@/layouts/components/app-sidebar/use-sidebar-collapse';
import { Routes } from '@/routes';
import { formatRelativeTime } from '@/utils/date';
import {
  LucideActivity,
  LucideLayoutList,
  LucideListChecks,
  LucideLoader2,
  LucidePlus,
  LucideSettings,
  LucideTrash2,
  LucideUndo2,
} from 'lucide-react';
import { ReactNode, useCallback, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useChatStreamStore } from '../../chat-stream/store';
import { useChatUrlParams } from '../../hooks/use-chat-url';
import { useHandleClickConversationCard } from '../../hooks/use-click-card';
import { useSelectDerivedConversationList } from '../../hooks/use-select-conversation-list';
import { ConversationDropdown } from '../conversation-dropdown';

function getConversationRelativeTime(conversation: IConversation) {
  return formatRelativeTime(conversation.update_time) || undefined;
}

type ChatSidebarProps = Pick<
  ReturnType<typeof useHandleClickConversationCard>,
  'handleConversationCardClick'
> & {
  settingsActive: boolean;
  multipleModelsActive: boolean;
  onOpenSettings: () => void;
  onOpenMultipleModels: () => void;
  onShowSingleChat: () => void;
};

export function CollapsibleChatSidebar(props: ChatSidebarProps) {
  const { collapsed } = useChatSidebarCollapse();

  return (
    <CollapsibleSecondarySidebar collapsed={collapsed}>
      <ChatSidebar {...props} />
    </CollapsibleSecondarySidebar>
  );
}

export function ChatSidebar({
  handleConversationCardClick,
  settingsActive,
  multipleModelsActive,
  onOpenSettings,
  onOpenMultipleModels,
  onShowSingleChat,
}: ChatSidebarProps) {
  const { t } = useTranslation();
  const { onBack } = useDetailSidebarNavigation(Routes.Chats);
  const {
    list: conversationList,
    total,
    addTemporaryConversation,
    removeTemporaryConversation,
    handleInputChange,
    searchString,
    loadingMore,
    handleScroll,
  } = useSelectDerivedConversationList();
  const { data } = useFetchChat();
  const { data: userInfo } = useFetchUserInfo();
  const {
    canAccessChatSettings,
    canCreateSession,
    canManageAllSessions,
    canDeleteOwnSession,
  } = useChatSessionAccess(data, userInfo.id);
  const { setCollapsed } = useChatSidebarCollapse();
  const { setCollapsed: setPrimarySidebarCollapsed } = useSidebarCollapse();
  const { removeSessions } = useRemoveSessions();
  const { setConversationBoth } = useChatUrlParams();
  const { conversationId } = useGetChatSearchParams();
  const removeStreamSessions = useChatStreamStore(
    (state) => state.removeSessions,
  );

  // Selection mode state
  const [selectionMode, setSelectionMode] = useState(false);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());

  // Toggle selection mode (click batch delete icon)
  const toggleSelectionMode = useCallback(() => {
    setSelectionMode(true);
    setSelectedIds(new Set());
  }, []);

  // Exit selection mode (click return icon)
  const exitSelectionMode = useCallback(() => {
    setSelectionMode(false);
    setSelectedIds(new Set());
  }, []);

  // Toggle single item selection
  const toggleSelection = useCallback((id: string) => {
    setSelectedIds((prev) => {
      const newSet = new Set(prev);
      if (newSet.has(id)) {
        newSet.delete(id);
      } else {
        newSet.add(id);
      }
      return newSet;
    });
  }, []);

  const canDeleteConversation = useCallback(
    (conversation: IConversation) =>
      conversation.source !== ChatSessionSource.EmbedWeb &&
      (canManageAllSessions ||
        (canDeleteOwnSession &&
          (conversation.user_id === userInfo.id || conversation.is_new))),
    [canManageAllSessions, canDeleteOwnSession, userInfo.id],
  );

  // Selected items that are still visible under the current search filter.
  // Batch deletion and the selected count must act on this set — selectedIds
  // alone would include items filtered out of view by the search.
  const visibleSelectedIds = useMemo(
    () =>
      conversationList
        .filter((x) => selectedIds.has(x.id) && canDeleteConversation(x))
        .map((x) => x.id),
    [conversationList, selectedIds, canDeleteConversation],
  );

  // Toggle select all
  const toggleSelectAll = useCallback(() => {
    const deletableConversations = conversationList.filter(
      canDeleteConversation,
    );
    setSelectedIds((prev) => {
      const allVisibleSelected =
        deletableConversations.length > 0 &&
        deletableConversations.every((x) => prev.has(x.id));
      if (allVisibleSelected) {
        return new Set();
      }
      return new Set(deletableConversations.map((x) => x.id));
    });
  }, [conversationList, canDeleteConversation]);

  // Batch delete
  const handleBatchDelete = useCallback(async () => {
    if (visibleSelectedIds.length === 0) {
      return;
    }

    const currentConversationDeleted = conversationId
      ? visibleSelectedIds.includes(conversationId)
      : false;
    const temporaryIdSet = new Set(
      conversationList.filter((item) => item.is_new).map((item) => item.id),
    );
    const persistedIds: string[] = [];
    const removedTemporaryIds: string[] = [];

    visibleSelectedIds.forEach((id) => {
      if (temporaryIdSet.has(id)) {
        removeTemporaryConversation(id);
        removedTemporaryIds.push(id);
      } else {
        persistedIds.push(id);
      }
    });

    let removeCode = -1;
    if (persistedIds.length > 0) {
      removeCode = await removeSessions(persistedIds);
    }

    // Purge the streaming store for every id that actually went away, aborting
    // any in-flight stream so it can't keep writing into a dead session.
    removeStreamSessions([
      ...removedTemporaryIds,
      ...(removeCode === 0 ? persistedIds : []),
    ]);

    if (currentConversationDeleted && conversationId) {
      const currentIsTemporary = temporaryIdSet.has(conversationId);
      const currentPersistedDeleted =
        persistedIds.includes(conversationId) && removeCode === 0;
      if (currentIsTemporary || currentPersistedDeleted) {
        setConversationBoth('', '');
      }
    }
    exitSelectionMode();
  }, [
    visibleSelectedIds,
    conversationId,
    conversationList,
    setConversationBoth,
    removeTemporaryConversation,
    removeSessions,
    removeStreamSessions,
    exitSelectionMode,
  ]);

  const selectedCount = visibleSelectedIds.length;

  const handleNewConversation = useCallback(() => {
    addTemporaryConversation();
    onShowSingleChat();
  }, [addTemporaryConversation, onShowSingleChat]);

  const handleConversationClick = useCallback(
    (selectedConversationId: string, isNew: boolean) => {
      handleConversationCardClick(selectedConversationId, isNew);
      onShowSingleChat();
    },
    [handleConversationCardClick, onShowSingleChat],
  );

  const renderConversationActions = useCallback(
    (conversation: IConversation, trigger: ReactNode) => {
      if (!canDeleteConversation(conversation)) {
        return null;
      }

      return (
        <ConversationDropdown
          conversation={conversation}
          removeTemporaryConversation={removeTemporaryConversation}
        >
          {trigger}
        </ConversationDropdown>
      );
    },
    [canDeleteConversation, removeTemporaryConversation],
  );

  const collapseSidebars = useCallback(() => {
    setCollapsed(true);
    setPrimarySidebarCollapsed(true);
  }, [setCollapsed, setPrimarySidebarCollapsed]);

  const menuItems = useMemo<SecondarySidebarMenuItem[]>(() => {
    if (!canAccessChatSettings) {
      return [];
    }

    return [
      {
        key: 'settings',
        icon: <LucideSettings className="size-4 shrink-0" />,
        label: t('common.configuration'),
        active: settingsActive,
        onSelect: onOpenSettings,
        testId: 'chat-settings',
      },
      {
        key: 'multiple-models',
        icon: <LucideActivity className="size-4 shrink-0" />,
        label: t('chat.multipleModels'),
        active: multipleModelsActive,
        onSelect: onOpenMultipleModels,
        testId: 'chat-detail-multimodel-toggle',
      },
    ];
  }, [
    canAccessChatSettings,
    multipleModelsActive,
    onOpenMultipleModels,
    onOpenSettings,
    settingsActive,
    t,
  ]);

  return (
    <SecondarySidebar
      title={data.name}
      onBack={onBack}
      onCollapse={collapseSidebars}
      className="w-[296px]"
      role="complementary"
      data-testid="chat-detail-sessions"
    >
      <div className="flex min-h-0 flex-1 flex-col px-5 pb-5">
        {canCreateSession && (
          <Button
            variant="outline"
            size="default"
            block
            className="mt-5 rounded-2xl border-border-default bg-transparent text-sm text-text-primary hover:bg-bg-card"
            onClick={handleNewConversation}
            data-testid="chat-detail-session-new"
          >
            <LucidePlus />
            {t('chat.newConversation')}
          </Button>
        )}

        <SecondarySidebarMenu
          items={menuItems}
          navigationLabel={data.name}
          className="overflow-visible px-0 pb-0 pt-5"
        />

        <Separator className="my-[30px]" />

        <div className="flex justify-between items-center mb-4">
          <div className="flex items-center gap-3">
            <span className="text-base">{t('chat.conversations')}</span>
            <data className="text-text-secondary text-xs" value={total}>
              {total}
            </data>
          </div>

          <div className="flex items-center gap-2">
            {selectionMode && (
              <Button
                variant="ghost"
                size="icon-xs"
                onClick={exitSelectionMode}
                data-testid="chat-detail-session-selection-exit"
              >
                <LucideUndo2 size={16} />
              </Button>
            )}

            {selectionMode && selectedCount > 0 ? (
              // Delete selected items
              <ConfirmDeleteDialog
                onOk={handleBatchDelete}
                title={t('chat.batchDeleteSessions')}
                content={{
                  title: t('chat.deleteSelectedConfirm', {
                    count: selectedCount,
                  }),
                }}
                testId="chat-detail-session-batch-delete-dialog"
                confirmButtonTestId="chat-detail-session-batch-delete-confirm"
                cancelButtonTestId="chat-detail-session-batch-delete-cancel"
              >
                <Button
                  variant="delete"
                  size="icon-xs"
                  data-testid="chat-detail-session-batch-delete"
                >
                  <LucideTrash2 />
                </Button>
              </ConfirmDeleteDialog>
            ) : (
              <Button
                variant="ghost"
                size="icon-xs"
                onClick={selectionMode ? toggleSelectAll : toggleSelectionMode}
                data-testid={
                  selectionMode
                    ? 'chat-detail-session-select-all'
                    : 'chat-detail-session-selection-enable'
                }
              >
                {selectionMode ? <LucideListChecks /> : <LucideLayoutList />}
              </Button>
            )}
          </div>
        </div>

        <div className="pb-4" role="search">
          <SearchInput
            className="rounded-[6px] border-border-default bg-transparent text-xs"
            onChange={handleInputChange}
            value={searchString}
            data-testid="chat-detail-session-search"
          ></SearchInput>
        </div>

        <div className="flex-1 overflow-auto" onScroll={handleScroll}>
          {selectionMode ? (
            <ul className="space-y-2" role="listbox" aria-multiselectable>
              {conversationList.map((x) => (
                <li
                  key={x.id}
                  className="flex min-w-0 items-center rounded-xl px-3 py-2 hover:bg-bg-card data-[selected=true]:bg-bg-card"
                  role="option"
                  aria-selected={selectedIds.has(x.id)}
                  data-selected={selectedIds.has(x.id)}
                  data-session-id={x.id}
                >
                  <label className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 has-[>button:disabled]:cursor-default">
                    <Checkbox
                      checked={selectedIds.has(x.id)}
                      onCheckedChange={() => toggleSelection(x.id)}
                      disabled={!canDeleteConversation(x)}
                      data-testid="chat-detail-session-checkbox"
                      data-session-id={x.id}
                    />

                    <TruncatedText
                      as="span"
                      className="min-w-0 truncate"
                      tooltip={x.name}
                      tooltipSide="right"
                    >
                      {x.name}
                    </TruncatedText>
                  </label>
                </li>
              ))}
            </ul>
          ) : (
            <ConversationList
              items={conversationList}
              label={t('chat.conversations')}
              selectedId={conversationId}
              onSelect={handleConversationClick}
              renderActions={renderConversationActions}
              getDescription={getConversationRelativeTime}
              testIdPrefix="chat-detail-session"
            />
          )}
          {loadingMore && (
            <LucideLoader2
              className="mx-auto size-4 animate-spin"
              role="status"
              aria-label={t('common.loading')}
            />
          )}
        </div>
      </div>
    </SecondarySidebar>
  );
}
