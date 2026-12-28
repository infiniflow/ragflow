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

import { CardContainer } from '@/components/card-container';
import { EmptyCardType } from '@/components/empty/constant';
import { EmptyAppCard } from '@/components/empty/empty';
import { NavGroupListFilterBar } from '@/layouts/components/nav-group-list-filter-bar';
import { PrivilegeManagementDialog } from '@/ee/components/privilege-management/privilege-management-dialog';
import { RenameDialog } from '@/components/rename-dialog';
import { Button } from '@/components/ui/button';
import { RAGFlowPagination } from '@/components/ui/ragflow-pagination';
import { Spin } from '@/components/ui/spin';
import { useCanCreateChat } from '@/ee/pages/next-chats/chat-session-access';
import { useShowPrivilegeDialog } from '@/ee/pages/next-chats/use-show-privilege-dialog';
import { ListDeletionKey } from '@/constants/list-deletion';
import { useGoToPreviousPageOnEmpty } from '@/hooks/logic-hooks';
import {
  useFetchChatFilters,
  useFetchChatList,
} from '@/hooks/use-chat-request';
import { pick } from 'lodash';
import { Plus } from 'lucide-react';
import { useCallback, useEffect, useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { useSearchParams } from 'react-router';
import { ChatCard } from './chat-card';
import { useCreateChatDialog } from './hooks/use-create-chat';
import { useRenameChat } from './hooks/use-rename-chat';
import { buildPermissionFilterCollection } from '@/ee/utils/permission-filter';

export default function ChatList() {
  const canCreateChat = useCanCreateChat();
  const {
    data,
    setPagination,
    pagination,
    handleInputChange,
    searchString,
    setSearchString,
    filterValue,
    setFilterValue,
    handleFilterSubmit,
    loading,
  } = useFetchChatList();
  const { t } = useTranslation();
  const { data: filterData } = useFetchChatFilters();
  const filters = [
    {
      field: 'owner',
      list: filterData.filter.owner,
      label: t('common.owner'),
    },
    ...buildPermissionFilterCollection(filterData.filter, t).filter(
      (filter) => filter.list.length > 0,
    ),
  ];
  const {
    initialChatName,
    chatRenameVisible,
    showChatRenameModal,
    hideChatRenameModal,
    onChatRenameOk,
    chatRenameLoading,
  } = useRenameChat();
  const {
    createChatVisible,
    showCreateChatModal,
    hideCreateChatModal,
    onCreateChatOk,
    createChatLoading,
  } = useCreateChatDialog();

  const handlePageChange = useCallback(
    (page: number, pageSize?: number) => {
      setPagination({ page, pageSize });
    },
    [setPagination],
  );
  useGoToPreviousPageOnEmpty(data?.chats?.length, loading, {
    deletionKey: ListDeletionKey.ChatList,
    searchString,
    setSearchString,
    filterValue,
    setFilterValue,
  });

  const handleShowCreateModal = useCallback(() => {
    showCreateChatModal();
  }, [showCreateChatModal]);

  const [searchParams, setSearchParams] = useSearchParams();
  const isCreate = searchParams.get('isCreate') === 'true';
  useEffect(() => {
    if (isCreate) {
      if (canCreateChat) {
        handleShowCreateModal();
      }
      searchParams.delete('isCreate');
      setSearchParams(searchParams);
    }
  }, [
    isCreate,
    canCreateChat,
    handleShowCreateModal,
    searchParams,
    setSearchParams,
  ]);

  const {
    handleShowPrivilegeModal,
    privilegeRecord,
    hidePrivilegeModal,
    privilegeModalVisible,
  } = useShowPrivilegeDialog();

  const renameDialogProps = useMemo(() => {
    if (chatRenameVisible) {
      return {
        hideModal: hideChatRenameModal,
        onOk: onChatRenameOk,
        initialName: initialChatName,
        loading: chatRenameLoading,
        title: initialChatName,
      };
    }
    if (createChatVisible) {
      return {
        hideModal: hideCreateChatModal,
        onOk: onCreateChatOk,
        initialName: '',
        loading: createChatLoading,
        title: t('chat.createChat'),
      };
    }
    return null;
  }, [
    chatRenameVisible,
    createChatVisible,
    hideChatRenameModal,
    onChatRenameOk,
    initialChatName,
    chatRenameLoading,
    hideCreateChatModal,
    onCreateChatOk,
    createChatLoading,
    t,
  ]);

  return (
    <>
      <article
        className="size-full min-w-0 flex flex-col"
        data-testid="chats-list"
      >
        <header className="mb-5 min-w-0 px-5 pt-5">
          <NavGroupListFilterBar
            onSearchChange={handleInputChange}
            searchString={searchString}
            filters={filters}
            value={filterValue}
            onChange={handleFilterSubmit}
          >
            {canCreateChat && (
              <Button
                data-testid="create-chat"
                size="icon"
                onClick={handleShowCreateModal}
                aria-label={t('chat.createChat')}
              >
                <Plus />
              </Button>
            )}
          </NavGroupListFilterBar>
        </header>

        {loading && !data?.chats?.length ? (
          <div className="flex flex-1 items-center justify-center">
            <Spin size="large" />
          </div>
        ) : data?.chats?.length ? (
          <>
            <CardContainer className="flex-1 overflow-auto px-5">
              {data?.chats.map((x) => (
                <ChatCard
                  key={x.id}
                  data={x}
                  showChatRenameModal={showChatRenameModal}
                  showPrivilegeModal={handleShowPrivilegeModal(x)}
                />
              ))}
            </CardContainer>

            <footer className="mt-4 px-5 pb-5">
              <RAGFlowPagination
                {...pick(pagination, 'current', 'pageSize')}
                total={pagination.total}
                onChange={handlePageChange}
              />
            </footer>
          </>
        ) : (
          <div className="flex-1 flex items-center justify-center">
            <EmptyAppCard
              showIcon
              size="large"
              className="w-[480px] p-14"
              isSearch={Boolean(searchString)}
              type={EmptyCardType.Chat}
              onClick={
                canCreateChat && !searchString
                  ? handleShowCreateModal
                  : undefined
              }
              testId="chats-empty-create"
            />
          </div>
        )}
      </article>

      {renameDialogProps && (
        <RenameDialog {...renameDialogProps}></RenameDialog>
      )}
      {privilegeModalVisible && (
        <PrivilegeManagementDialog
          hideModal={hidePrivilegeModal}
          initialValues={privilegeRecord}
        ></PrivilegeManagementDialog>
      )}
    </>
  );
}
