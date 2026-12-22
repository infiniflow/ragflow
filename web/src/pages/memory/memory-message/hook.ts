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

import message from '@/components/ui/message';
import { useHandleSearchChange } from '@/hooks/logic-hooks';
import memoryService, { getMemoryDetailById } from '@/services/memory-service';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { t } from 'i18next';
import { useCallback, useState } from 'react';
import { useParams, useSearchParams } from 'react-router';
import { MemoryApiAction } from '../constant';
import {
  IMessageContentProps,
  IMessageTableProps,
} from '../memory-message/interface';
import { IMessageInfo } from './interface';

export const useFetchMemoryMessageList = () => {
  const { id } = useParams();
  const [searchParams] = useSearchParams();
  const memoryBaseId = searchParams.get('id') || id;
  const { handleInputChange, searchString, pagination, setPagination } =
    useHandleSearchChange();
  const queryKey: (MemoryApiAction | number)[] = [
    MemoryApiAction.FetchMemoryMessage,
  ];
  const { data, isFetching: loading } = useQuery<IMessageTableProps>({
    queryKey: [...queryKey, searchString, pagination],
    initialData: {} as IMessageTableProps,
    gcTime: 0,
    refetchInterval: (query) => {
      const status = query.state.data?.consolidation?.status;
      // waiting is a queued pass parked behind extraction: still moving, so keep
      // the view fresh instead of freezing it as if the pass were done.
      return status === 'pending' ||
        status === 'running' ||
        status === 'waiting'
        ? 4000
        : false;
    },
    queryFn: async () => {
      if (memoryBaseId) {
        const { data } = await getMemoryDetailById(memoryBaseId as string, {
          keywords: searchString,
          page: pagination.current,
          page_size: pagination.pageSize,
        });
        return data?.data ?? {};
      } else {
        return {};
      }
    },
  });

  return {
    data,
    loading,
    handleInputChange,
    searchString,
    pagination,
    setPagination,
  };
};

// The displayed memory is `?id=` first, route param second; the action has to
// resolve the same way, or a page opened with a query id consolidates a
// different memory than the one on screen.
const useDisplayedMemoryId = () => {
  const { id } = useParams();
  const [searchParams] = useSearchParams();
  return searchParams.get('id') || (id as string);
};

export const useConsolidationAction = () => {
  const queryClient = useQueryClient();
  const memoryId = useDisplayedMemoryId();
  const { mutateAsync, isPending } = useMutation({
    mutationKey: [MemoryApiAction.TriggerMemoryConsolidation],
    mutationFn: async () => {
      const res = await memoryService.triggerMemoryConsolidation({
        memory_id: memoryId as string,
      });
      return res;
    },
    onSuccess: () => {
      message.success(t('memory.messages.consolidationQueued'));
      queryClient.invalidateQueries({
        queryKey: [MemoryApiAction.FetchMemoryMessage],
      });
    },
    onError: () => {
      message.error(t('memory.messages.consolidationQueueFailed'));
    },
  });

  return {
    handleConsolidate: mutateAsync,
    consolidating: isPending,
  };
};

// useResetConsolidation clears the rows a failed pass marked and queues the memory
// again. It is a separate action because a plain trigger keeps the marks, so the
// same rows would fail and be skipped again.
export const useResetConsolidation = () => {
  const queryClient = useQueryClient();
  const memoryId = useDisplayedMemoryId();
  const { mutateAsync, isPending } = useMutation({
    mutationKey: [MemoryApiAction.ResetMemoryConsolidation],
    mutationFn: async () => {
      const res = await memoryService.resetMemoryConsolidation({
        memory_id: memoryId as string,
      });
      return res;
    },
    onSuccess: () => {
      message.success(t('memory.messages.consolidationResetQueued'));
      queryClient.invalidateQueries({
        queryKey: [MemoryApiAction.FetchMemoryMessage],
      });
    },
    onError: () => {
      message.error(t('memory.messages.consolidationQueueFailed'));
    },
  });

  return {
    handleResetConsolidation: mutateAsync,
    resetting: isPending,
  };
};

export const useMessageAction = () => {
  const queryClient = useQueryClient();
  const { id: memoryId } = useParams();
  const [selectedMessage, setSelectedMessage] = useState<IMessageInfo>(
    {} as IMessageInfo,
  );
  const [showDeleteDialog, setShowDeleteDialog] = useState(false);
  const handleClickDeleteMessage = useCallback((message: IMessageInfo) => {
    setSelectedMessage(message);
    setShowDeleteDialog(true);
  }, []);

  const handleDeleteMessage = useCallback(() => {
    // delete message
    memoryService
      .deleteMemoryMessage({
        memory_id: memoryId,
        message_id: selectedMessage.message_id,
      })
      .then((data: any) => {
        if (data.data.code === 0) {
          message.success(t('message.deleted'));
          queryClient.invalidateQueries({
            queryKey: [MemoryApiAction.FetchMemoryMessage],
          });
        }
      });
    setShowDeleteDialog(false);
  }, [selectedMessage.message_id, queryClient, memoryId]);

  const handleUpdateMessageState = useCallback(
    async (messageInfo: IMessageInfo, enable: boolean): Promise<boolean> => {
      try {
        const { data } = await memoryService.updateMessageState({
          memory_id: memoryId,
          message_id: messageInfo.message_id,
          status: enable || false,
        });
        if (data.code === 0) {
          message.success(t('message.updated'));
          queryClient.invalidateQueries({
            queryKey: [MemoryApiAction.FetchMemoryMessage],
          });
          return true;
        }
        return false;
      } catch {
        return false;
      }
    },
    [queryClient, memoryId],
  );

  const handleClickUpdateMessageState = useCallback(
    (messageInfo: IMessageInfo, enable: boolean): Promise<boolean> => {
      setSelectedMessage(messageInfo);
      return handleUpdateMessageState(messageInfo, enable);
    },
    [handleUpdateMessageState],
  );

  const [showMessageContentDialog, setShowMessageContentDialog] =
    useState(false);
  const [selectedMessageContent, setSelectedMessageContent] =
    useState<IMessageContentProps>({} as IMessageContentProps);

  const {
    data: messageContent,
    isPending: fetchMessageContentLoading,
    mutateAsync: fetchMessageContent,
  } = useMutation<IMessageContentProps, Error, IMessageInfo>({
    mutationKey: [
      MemoryApiAction.FetchMessageContent,
      selectedMessage.message_id,
    ],

    mutationFn: async (selectedMessage: IMessageInfo) => {
      setShowMessageContentDialog(true);
      const res = await memoryService.getMessageContent({
        memory_id: memoryId,
        message_id: selectedMessage.message_id,
      });
      if (res.data.code === 0) {
        setSelectedMessageContent(res.data.data);
      } else {
        message.error(res.data.message);
      }
      return res.data.data;
    },
  });

  const handleClickMessageContentDialog = useCallback(
    (message: IMessageInfo) => {
      setSelectedMessage(message);
      fetchMessageContent(message);
    },
    [fetchMessageContent],
  );

  return {
    selectedMessage,
    setSelectedMessage,
    showDeleteDialog,
    setShowDeleteDialog,
    handleClickDeleteMessage,
    handleDeleteMessage,
    handleUpdateMessageState,
    messageContent,
    fetchMessageContentLoading,
    fetchMessageContent,
    selectedMessageContent,
    showMessageContentDialog,
    setShowMessageContentDialog,
    handleClickMessageContentDialog,
    handleClickUpdateMessageState,
  };
};
