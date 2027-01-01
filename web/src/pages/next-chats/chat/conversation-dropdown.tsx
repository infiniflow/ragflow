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
import { DeleteDropdownMenuItem } from '@/components/delete-dropdown-menu-item';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { RenameDialog } from '@/components/rename-dialog';
import {
  useGetChatSearchParams,
  useRemoveSessions,
  useUpdateSession,
} from '@/hooks/use-chat-request';
import { IConversation } from '@/interfaces/database/chat';
import { Pencil, Trash2 } from 'lucide-react';
import {
  MouseEventHandler,
  PropsWithChildren,
  useCallback,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';
import { useChatStreamStore } from '../chat-stream/store';
import { useChatUrlParams } from '../hooks/use-chat-url';

export function ConversationDropdown({
  children,
  conversation,
  removeTemporaryConversation,
}: PropsWithChildren & {
  conversation: IConversation;
  removeTemporaryConversation?: (conversationId: string) => void;
}) {
  const { t } = useTranslation();
  const { setConversationBoth } = useChatUrlParams();
  const { removeSessions } = useRemoveSessions();
  const { updateSession, loading: renameLoading } = useUpdateSession();
  const { conversationId, isNew } = useGetChatSearchParams();
  const [renameVisible, setRenameVisible] = useState(false);
  const removeStreamSessions = useChatStreamStore(
    (state) => state.removeSessions,
  );

  const handleDelete: MouseEventHandler<HTMLDivElement> =
    useCallback(async () => {
      if (isNew === 'true' && removeTemporaryConversation) {
        removeTemporaryConversation(conversation.id);
        removeStreamSessions([conversation.id]);
        if (conversationId === conversation.id) {
          setConversationBoth('', '');
        }
      } else {
        const code = await removeSessions([conversation.id]);
        if (code === 0) {
          removeStreamSessions([conversation.id]);
          setConversationBoth('', '');
        }
      }
    }, [
      conversation.id,
      conversationId,
      isNew,
      removeSessions,
      removeStreamSessions,
      removeTemporaryConversation,
      setConversationBoth,
    ]);

  const handleShowRename = useCallback(() => {
    setRenameVisible(true);
  }, []);

  const handleHideRename = useCallback(() => {
    setRenameVisible(false);
  }, []);

  const handleRename = useCallback(
    async (name: string) => {
      const result = await updateSession({
        chatId: conversation.chat_id,
        sessionId: conversation.id,
        params: { name },
      });
      return result?.code === 0;
    },
    [conversation.chat_id, conversation.id, updateSession],
  );

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>{children}</DropdownMenuTrigger>
        <DropdownMenuContent>
          {!conversation.is_new && (
            <DropdownMenuItem justifyBetween={false} onClick={handleShowRename}>
              <Pencil /> {t('common.rename')}
            </DropdownMenuItem>
          )}
          <ConfirmDeleteDialog onOk={handleDelete}>
            <DeleteDropdownMenuItem
              justifyBetween={false}
              onSelect={(e) => {
                e.preventDefault();
              }}
              onClick={(e) => {
                e.stopPropagation();
              }}
              data-testid="chat-detail-session-delete"
              data-session-id={conversation.id}
            >
              <Trash2 /> {t('common.delete')}
            </DeleteDropdownMenuItem>
          </ConfirmDeleteDialog>
        </DropdownMenuContent>
      </DropdownMenu>
      {renameVisible && !conversation.is_new && (
        <RenameDialog
          hideModal={handleHideRename}
          onOk={handleRename}
          initialName={conversation.name}
          title={conversation.name}
          loading={renameLoading}
        />
      )}
    </>
  );
}
