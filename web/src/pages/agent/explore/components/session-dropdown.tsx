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
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { AgentSessionSource } from '@/constants/agent';
import { useDeleteAgentSession } from '@/hooks/use-agent-request';
import { useCanDeleteAgentSession } from '@/ee/pages/agent/use-can-delete-agent-session';
import { IAgentLogResponse } from '@/interfaces/database/agent';
import { Trash2 } from 'lucide-react';
import { MouseEventHandler, PropsWithChildren, useCallback } from 'react';
import { useTranslation } from 'react-i18next';
import { useExploreUrlParams } from '../hooks/use-explore-url-params';

interface SessionDropdownProps {
  session: IAgentLogResponse & { is_new?: boolean };
  removeTemporarySession?: (sessionId: string) => void;
}

export function SessionDropdown({
  children,
  session,
  removeTemporarySession,
}: PropsWithChildren<SessionDropdownProps>) {
  const { t } = useTranslation();
  const { canvasId, setSessionId, sessionId } = useExploreUrlParams();
  const { deleteAgentSession } = useDeleteAgentSession();
  const canDelete = useCanDeleteAgentSession(session);

  const handleDelete: MouseEventHandler<HTMLDivElement> =
    useCallback(async () => {
      if (session.is_new && removeTemporarySession) {
        removeTemporarySession(session.id);
      } else if (canvasId) {
        const code = await deleteAgentSession({
          canvasId,
          sessionId: session.id,
        });
        if (code === 0 && sessionId === session.id) {
          setSessionId('', true);
        }
      }
    }, [
      session.is_new,
      session.id,
      removeTemporarySession,
      canvasId,
      deleteAgentSession,
      sessionId,
      setSessionId,
    ]);

  if (!canDelete || session.source === AgentSessionSource.EmbedWeb) {
    return null;
  }

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>{children}</DropdownMenuTrigger>
      <DropdownMenuContent>
        <ConfirmDeleteDialog onOk={handleDelete}>
          <DeleteDropdownMenuItem
            onSelect={(e) => {
              e.preventDefault();
            }}
            onClick={(e) => {
              e.stopPropagation();
            }}
          >
            {t('common.delete')} <Trash2 />
          </DeleteDropdownMenuItem>
        </ConfirmDeleteDialog>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
