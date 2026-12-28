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
import message from '@/components/ui/message';
import { useApplyDatasetParserConfig } from '@/hooks/use-apply-dataset-parser-config';
import { useTranslation } from 'react-i18next';

type ApplyParserConfigDialogProps = {
  datasetId: string;
  // What the operator tabs started from, in the shape the configuration is
  // stored in. The applied diff is computed on write, so the values have to
  // travel with the request: without them a switch the form filled in as "off"
  // reads as one the user turned off.
  parserConfigDefaults?: Record<string, any>;
  open: boolean;
  onOpenChange: (open: boolean) => void;
};

export function ApplyParserConfigDialog({
  datasetId,
  parserConfigDefaults,
  open,
  onOpenChange,
}: ApplyParserConfigDialogProps) {
  const { t } = useTranslation();
  const { mutateAsync, isPending, error, reset } =
    useApplyDatasetParserConfig(datasetId);

  const handleCancel = () => {
    if (isPending) {
      return;
    }
    reset();
    onOpenChange(false);
  };

  const handleApply = async () => {
    if (isPending) {
      return;
    }
    try {
      await mutateAsync(parserConfigDefaults);
      message.success(t('knowledgeConfiguration.parserSettingsApplied'));
      onOpenChange(false);
    } catch {
      // Keep the dialog open so Yes can retry the operation.
    }
  };

  return (
    <ConfirmDeleteDialog
      open={open}
      title={t('knowledgeConfiguration.applyParserSettingsTitle')}
      content={{
        title: t('knowledgeConfiguration.parserSettingsChangeWarning'),
        node: error ? (
          <p role="alert" className="text-state-error text-sm">
            {t('knowledgeConfiguration.parserSettingsApplyFailed')}{' '}
            {error.message}
          </p>
        ) : null,
      }}
      okButtonText={t('common.yes')}
      cancelButtonText={t('common.no')}
      onOk={handleApply}
      onCancel={handleCancel}
    ></ConfirmDeleteDialog>
  );
}
