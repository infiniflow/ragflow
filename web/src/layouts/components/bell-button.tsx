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
