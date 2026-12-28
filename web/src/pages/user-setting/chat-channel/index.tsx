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

import { FeatureGate } from '@/components/feature-gate';
import { useVisibleRoleIntegrationItems } from '@/ee/hooks/use-visible-role-integration-items';
import { useTranslation } from 'react-i18next';
import { AvailableIntegrationCard } from '../components/available-integration-card';
import { ProfileSettingWrapperCard } from '../components/user-setting-header';
import AddChatChannelModal from './add-channel-modal';
import { AddedChannelCard } from './component/added-channel-card';
import { ChatChannelKey, useChatChannelInfo } from './constant';
import { useAddChatChannel, useListChatChannel } from './hooks';

const ChatChannel = () => {
  const { t } = useTranslation();
  const { chatChannelInfo } = useChatChannelInfo();
  const channelTemplates = useVisibleRoleIntegrationItems(
    'chat_channel',
    Object.values(ChatChannelKey)
      .filter(
        (id) =>
          [
            ChatChannelKey.DISCORD,
            ChatChannelKey.DINGTALK,
            ChatChannelKey.FEISHU,
            ChatChannelKey.TELEGRAM,
            ChatChannelKey.QQBOT,
            ChatChannelKey.WECOM,
            ChatChannelKey.WHATSAPP,
          ].includes(id), // Show only selected chat channels
      )
      .map((id) => ({
        id,
        name: chatChannelInfo[id].name,
        description: chatChannelInfo[id].description,
        icon: chatChannelInfo[id].icon,
      })),
  );

  const { categorizedList } = useListChatChannel();

  const {
    activeChannel,
    editingRecord,
    loading,
    modalVisible,
    hideModal,
    showAddingModal,
    showEditingModal,
    handleOk,
  } = useAddChatChannel();

  return (
    <ProfileSettingWrapperCard
      header={
        <header>
          <h2 className="text-2xl font-medium text-text-primary">
            {t('setting.chatChannels')}
          </h2>
          <p className="mt-1 text-sm text-text-secondary">
            {t('setting.chatChannelsDescription')}
          </p>
        </header>
      }
    >
      <div className="h-full p-5 overflow-x-hidden overflow-y-auto">
        <section className="flex flex-col gap-3">
          {categorizedList?.length <= 0 && (
            <div className="text-text-secondary w-full flex justify-center items-center h-20">
              {t('setting.channelEmptyTip')}
            </div>
          )}
          {categorizedList.map((item, index) => (
            <AddedChannelCard key={index} {...item} onEdit={showEditingModal} />
          ))}
        </section>

        <section className="mt-8">
          <header className="flex flex-row items-center justify-between space-y-0 p-0 pb-4">
            <h2 className="text-2xl font-medium">
              {t('setting.availableChannels')}
              <div className="text-sm text-text-secondary font-normal mt-1.5">
                {t('setting.availableChannelsDescription')}
              </div>
            </h2>
          </header>

          <ul className="@container grid sm:grid-cols-1 lg:grid-cols-2 xl:grid-cols-2 2xl:grid-cols-4 3xl:grid-cols-4 gap-4">
            {channelTemplates.map((item) => (
              <li key={item.id} className="h-full">
                <AvailableIntegrationCard
                  icon={item.icon}
                  name={item.name}
                  description={item.description}
                  onAdd={() => showAddingModal(item)}
                />
              </li>
            ))}
          </ul>
        </section>
      </div>

      {modalVisible && (
        <AddChatChannelModal
          visible
          loading={loading}
          hideModal={hideModal}
          onOk={handleOk}
          channel={activeChannel}
          record={editingRecord}
        />
      )}
    </ProfileSettingWrapperCard>
  );
};

export default function ChatChannelPage() {
  return (
    <FeatureGate feature="chatChannels">
      <ChatChannel />
    </FeatureGate>
  );
}
