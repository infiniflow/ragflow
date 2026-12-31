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

import { RAGFlowAvatar } from '@/components/ragflow-avatar';
import { ButtonLoading } from '@/components/ui/button';
import { RAGFlowTooltip } from '@/components/ui/tooltip';
import { IFlow } from '@/interfaces/database/agent';
import { formatDate } from '@/utils/date';
import { BookPlus } from 'lucide-react';
import { useCallback, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useIsPipeline } from '../hooks/use-is-pipeline';
import { AliasFormDialog } from './alias-form-dialog';

interface PublishConfirmDialogProps {
  agentDetail: IFlow;
  loading: boolean;
  onPublish: (alias?: string) => void;
  disabled?: boolean;
  disabledReason?: string;
}

export function PublishConfirmDialog({
  agentDetail,
  loading,
  onPublish,
  disabled,
  disabledReason,
}: PublishConfirmDialogProps) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const isPipeline = useIsPipeline();

  const lastPublished = useMemo(() => {
    if (agentDetail?.last_publish_time) {
      return formatDate(agentDetail.last_publish_time);
    }
    return '';
  }, [agentDetail.last_publish_time]);

  const handleTriggerClick = useCallback(() => {
    setOpen(true);
  }, []);

  const triggerButton = (
    <ButtonLoading
      variant={'secondary'}
      loading={loading}
      disabled={disabled}
      onClick={handleTriggerClick}
    >
      <BookPlus /> {t('flow.release')}
    </ButtonLoading>
  );

  return (
    <>
      {disabled && disabledReason ? (
        <RAGFlowTooltip tooltip={disabledReason} asChild>
          <span className="inline-flex cursor-not-allowed">
            {triggerButton}
          </span>
        </RAGFlowTooltip>
      ) : (
        triggerButton
      )}
      <AliasFormDialog
        open={open}
        onOpenChange={setOpen}
        title={t('flow.confirmPublish')}
        description={t(
          `flow.${isPipeline ? 'publishIngestionPipeline' : 'publishAgent'}`,
        )}
        onSubmit={onPublish}
      >
        <section className="bg-bg-input px-2.5 py-4 rounded border border-border-default">
          <div className="flex gap-2.5 items-center">
            <RAGFlowAvatar
              avatar={agentDetail.avatar}
              name={agentDetail.title}
              className="size-8"
            />
            <span
              className="text-text-primary text-lg break-all"
              title={agentDetail.title}
            >
              {agentDetail.title}
            </span>
          </div>
        </section>

        {lastPublished && (
          <div className="flex items-center text-sm text-text-secondary gap-2">
            <span>{t('flow.lastPublished')}:</span>
            <span>{lastPublished}</span>
          </div>
        )}
      </AliasFormDialog>
    </>
  );
}
