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

import { Button } from '@/components/ui/button';
import { RAGFlowTooltip } from '@/components/ui/tooltip';
import { cn } from '@/lib/utils';
import { BellRing } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { TeamInvitationReminderDialog } from '@/ee/layouts/components/team-invitation-reminder-dialog';

export function BellButton({ className }: { className?: string }) {
  const { t } = useTranslation();

  return (
    <TeamInvitationReminderDialog>
      <RAGFlowTooltip asChild tooltip={t('header.teamInvitation')}>
        <Button
          variant="ghost"
          size="icon"
          aria-label={t('header.teamInvitation')}
          className={cn('group size-10 shrink-0 lg:size-8', className)}
          dot
        >
          <BellRing className="size-5 animate-bell-shake group-hover:animate-none lg:size-4" />
        </Button>
      </RAGFlowTooltip>
    </TeamInvitationReminderDialog>
  );
}
