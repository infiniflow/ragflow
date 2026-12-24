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

import { CategorizedSelect } from '@/components/categorized-select';
import { RAGFlowAvatar } from '@/components/ragflow-avatar';
import { Button } from '@/components/ui/button';
import { Modal } from '@/components/ui/modal/modal';
import {
  useFetchAgentById,
  useFetchAgentListInfinite,
} from '@/hooks/use-agent-request';
import {
  useFetchChatById,
  useFetchChatListInfinite,
} from '@/hooks/use-chat-request';
import { useDebounce } from 'ahooks';
import { MessagesSquare, Network } from 'lucide-react';
import { useCallback, useId, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  ChatChannelTargetType,
  toChatChannelBinding,
  toChatChannelTargetValue,
} from '../connect-target';
import { useConnectChatChannelDialog } from '../hooks';
import { IChatChannelBase } from '../interface';

const ConnectDialogModal = ({
  visible,
  hideModal,
  channel,
}: {
  visible: boolean;
  hideModal: () => void;
  channel?: IChatChannelBase;
}) => {
  if (!visible) {
    return null;
  }

  return <ConnectDialogContent hideModal={hideModal} channel={channel} />;
};

function getTargetValue(channel?: IChatChannelBase) {
  return channel?.agent_id
    ? toChatChannelTargetValue(ChatChannelTargetType.Agent, channel.agent_id)
    : toChatChannelTargetValue(ChatChannelTargetType.Chat, channel?.chat_id);
}

// Keep the selected target listed when its page hasn't loaded yet, so the
// trigger and the option list can resolve it by id.
function withTarget<T extends { id: string }>(items: T[], target?: T) {
  if (!target || items.some((item) => item.id === target.id)) {
    return items;
  }
  return [...items, target];
}

function ConnectDialogContent({
  hideModal,
  channel,
}: {
  hideModal: () => void;
  channel?: IChatChannelBase;
}) {
  const { t } = useTranslation();
  const selectId = useId();
  const { connect, connecting } = useConnectChatChannelDialog();
  const [targetValue, setTargetValue] = useState<string | undefined>(() =>
    getTargetValue(channel),
  );
  const [activeCategory, setActiveCategory] = useState<string>(() =>
    channel?.agent_id
      ? ChatChannelTargetType.Agent
      : ChatChannelTargetType.Chat,
  );
  const [searchString, setSearchString] = useState('');
  const debouncedSearchString = useDebounce(searchString, { wait: 500 });

  const dialogPage = useFetchChatListInfinite(debouncedSearchString);
  const agentPage = useFetchAgentListInfinite(debouncedSearchString);

  const binding = useMemo(
    () => toChatChannelBinding(targetValue),
    [targetValue],
  );
  // Only fetch the selected target when the loaded pages don't contain it.
  const missingChatId =
    binding.chat_id &&
    !dialogPage.chats.some((chat) => chat.id === binding.chat_id)
      ? binding.chat_id
      : undefined;
  const missingAgentId =
    binding.agent_id &&
    !agentPage.agents.some((agent) => agent.id === binding.agent_id)
      ? binding.agent_id
      : undefined;
  const { data: selectedChat, isFetching: selectedChatLoading } =
    useFetchChatById(missingChatId);
  const { data: selectedAgent, isFetching: selectedAgentLoading } =
    useFetchAgentById(missingAgentId);

  const categories = useMemo(
    () => [
      {
        value: ChatChannelTargetType.Chat,
        label: t('setting.chatChannelChatTab'),
        icon: <MessagesSquare className="size-4" />,
        count: dialogPage.total,
      },
      {
        value: ChatChannelTargetType.Agent,
        label: t('setting.chatChannelAgent'),
        icon: <Network className="size-4" />,
        count: agentPage.total,
      },
    ],
    [agentPage.total, dialogPage.total, t],
  );

  const options = useMemo(() => {
    const chats = withTarget(dialogPage.chats, selectedChat);
    const agents = withTarget(agentPage.agents, selectedAgent);

    return [
      {
        value: ChatChannelTargetType.Chat,
        label: t('setting.chatChannelChatTab'),
        options: chats.map((chat) => ({
          label: chat.name,
          value: toChatChannelTargetValue(ChatChannelTargetType.Chat, chat.id)!,
          icon: (
            <RAGFlowAvatar
              className="size-4"
              avatar={chat.icon}
              name={chat.name}
            />
          ),
        })),
      },
      {
        value: ChatChannelTargetType.Agent,
        label: t('setting.chatChannelAgent'),
        options: agents.map((agent) => ({
          label: agent.title,
          value: toChatChannelTargetValue(
            ChatChannelTargetType.Agent,
            agent.id,
          )!,
          icon: (
            <RAGFlowAvatar
              className="size-4"
              avatar={agent.avatar}
              name={agent.title}
            />
          ),
        })),
      },
    ];
  }, [agentPage.agents, dialogPage.chats, selectedAgent, selectedChat, t]);

  const { fetchNextPage: fetchNextChatPage } = dialogPage;
  const { fetchNextPage: fetchNextAgentPage } = agentPage;
  const isAgentCategory = activeCategory === ChatChannelTargetType.Agent;
  const hasMore = isAgentCategory
    ? agentPage.hasNextPage
    : dialogPage.hasNextPage;
  const loadingMore = isAgentCategory
    ? agentPage.isFetching
    : dialogPage.isFetching;
  const targetLoading = selectedChatLoading || selectedAgentLoading;

  const handleTargetChange = useCallback((value: string) => {
    setTargetValue(value || undefined);
  }, []);

  const handleLoadMore = useCallback(
    (category: string) => {
      if (category === ChatChannelTargetType.Agent) {
        fetchNextAgentPage();
      } else {
        fetchNextChatPage();
      }
    },
    [fetchNextAgentPage, fetchNextChatPage],
  );

  const handleOpenChange = useCallback(
    (open: boolean) => {
      if (!open) {
        hideModal();
      }
    },
    [hideModal],
  );

  const handleConfirm = async () => {
    if (!channel) {
      return;
    }
    const result = await connect({ channelId: channel.id, targetValue });
    if (result.code === 0) {
      hideModal();
    }
  };

  return (
    <Modal
      title={t('setting.connectDialogTitle', { name: channel?.name })}
      open
      maskClosable={false}
      onOpenChange={handleOpenChange}
      footer={
        <div className="flex justify-end gap-2">
          <Button variant={'outline'} onClick={hideModal}>
            {t('common.cancel')}
          </Button>
          <Button onClick={handleConfirm} disabled={connecting}>
            {t('common.save')}
          </Button>
        </div>
      }
    >
      <div className="px-2 py-4 flex flex-col gap-1.5">
        <label htmlFor={selectId} className="text-sm text-text-secondary">
          {t('setting.selectDialog')}
        </label>
        <CategorizedSelect
          triggerId={selectId}
          categories={categories}
          activeCategory={activeCategory}
          onCategoryChange={setActiveCategory}
          options={options}
          value={targetValue}
          onChange={handleTargetChange}
          allowClear
          showSelectedIcon
          placeholder={t('setting.selectDialog')}
          alwaysShowSearch
          shouldFilter={false}
          onSearchChange={setSearchString}
          onLoadMore={handleLoadMore}
          hasMore={hasMore}
          loadingMore={loadingMore}
          loading={targetLoading}
        />
        <p className="text-xs text-text-secondary/70 mt-1">
          {t('setting.connectDialogTip')}
        </p>
      </div>
    </Modal>
  );
}

export default ConnectDialogModal;
