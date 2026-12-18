import {
  ConfirmDeleteDialog,
  ConfirmDeleteDialogNode,
} from '@/components/confirm-delete-dialog';
import { DeleteDropdownMenuItem } from '@/components/delete-dropdown-menu-item';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { ChatDropdownGuard } from '@/ee/pages/next-chats/chat-dropdown-guard';
import { useChatSessionAccess } from '@/ee/pages/next-chats/chat-session-access';
import { useDeleteChat } from '@/hooks/use-chat-request';
import { useFetchUserInfo } from '@/hooks/use-user-setting-request';
import { IDialog } from '@/interfaces/database/chat';
import { PenLine, Trash2 } from 'lucide-react';
import { MouseEventHandler, PropsWithChildren, useCallback } from 'react';
import { useTranslation } from 'react-i18next';
import { useRenameChat } from './hooks/use-rename-chat';

export function ChatDropdown({
  chat,
  children,
  showChatRenameModal,
  showPrivilegeModal,
}: PropsWithChildren &
  Pick<ReturnType<typeof useRenameChat>, 'showChatRenameModal'> & {
    chat: IDialog;
    showPrivilegeModal(): void;
  }) {
  const { t } = useTranslation();
  const { deleteChat } = useDeleteChat();
  const { data: userInfo } = useFetchUserInfo();
  const { canManageAll, canDeleteChat, canShareChat } = useChatSessionAccess(
    chat,
    userInfo?.id,
  );

  const handleShowChatRenameModal: MouseEventHandler<HTMLDivElement> =
    useCallback(
      (e) => {
        e.stopPropagation();
        showChatRenameModal(chat);
      },
      [chat, showChatRenameModal],
    );

  const handleDelete: MouseEventHandler<HTMLDivElement> = useCallback(() => {
    deleteChat(chat.id);
  }, [chat.id, deleteChat]);

  if (!canManageAll && !canDeleteChat && !canShareChat) {
    return null;
  }

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>{children}</DropdownMenuTrigger>
      <DropdownMenuContent>
        <ChatDropdownGuard
          showPrivilegeModal={showPrivilegeModal}
          canManage={canManageAll}
          canDelete={canDeleteChat}
          canShare={canShareChat}
          manageItems={
            <DropdownMenuItem
              justifyBetween={false}
              onClick={handleShowChatRenameModal}
            >
              <PenLine /> {t('common.rename')}
            </DropdownMenuItem>
          }
          deleteItems={
            <>
              <DropdownMenuSeparator />
              <ConfirmDeleteDialog
                onOk={handleDelete}
                title={t('deleteModal.delChat')}
                content={{
                  node: (
                    <ConfirmDeleteDialogNode
                      avatar={{ avatar: chat.icon, name: chat.name }}
                      name={chat.name}
                    />
                  ),
                }}
              >
                <DeleteDropdownMenuItem
                  justifyBetween={false}
                  onSelect={(e) => {
                    e.preventDefault();
                  }}
                  onClick={(e) => {
                    e.stopPropagation();
                  }}
                >
                  <Trash2 /> {t('common.delete')}
                </DeleteDropdownMenuItem>
              </ConfirmDeleteDialog>
            </>
          }
        />
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
