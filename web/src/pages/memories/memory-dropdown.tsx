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
import {
  MemoryDropdownGuard,
  shouldShowMemoryDropdown,
} from '@/ee/pages/memories/memory-dropdown-guard';
import { PenLine, Trash2 } from 'lucide-react';
import { MouseEventHandler, PropsWithChildren, useCallback } from 'react';
import { useTranslation } from 'react-i18next';
import { useDeleteMemory } from './hooks';
import { IMemory } from './interface';

export function MemoryDropdown({
  children,
  memory,
  showMemoryRenameModal,
  showPrivilegeModal,
}: PropsWithChildren & {
  memory: IMemory;
  showMemoryRenameModal: (memory: IMemory) => void;
  showPrivilegeModal(): void;
}) {
  const { t } = useTranslation();
  const { deleteMemory } = useDeleteMemory();

  const handleShowChatRenameModal: MouseEventHandler<HTMLDivElement> =
    useCallback(
      (e) => {
        e.stopPropagation();
        showMemoryRenameModal(memory);
      },
      [memory, showMemoryRenameModal],
    );
  const handleDelete: MouseEventHandler<HTMLDivElement> = useCallback(() => {
    deleteMemory({ memory_id: memory.id });
  }, [memory, deleteMemory]);

  if (!shouldShowMemoryDropdown(memory)) {
    return null;
  }

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>{children}</DropdownMenuTrigger>
      <DropdownMenuContent>
        <MemoryDropdownGuard
          memory={memory}
          showPrivilegeModal={showPrivilegeModal}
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
                title={t('deleteModal.delMemory')}
                content={{
                  node: (
                    <ConfirmDeleteDialogNode
                      avatar={{ avatar: memory.avatar, name: memory.name }}
                      name={memory.name}
                      warnText={t('memories.delMemoryWarn')}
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
