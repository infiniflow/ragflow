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
import { FileIcon } from '@/components/icon-font';
import { MoreButton } from '@/components/more-button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Switch } from '@/components/ui/switch';
import { DocumentType } from '@/constants/knowledge';
import {
  DocumentDrawingAction,
  DocumentPrivilegeAction,
  useDocumentActionCellOverrides,
} from '@/ee/pages/dataset/dataset/dataset-action-cell-seams';
import { UseRowSelectionType } from '@/hooks/logic-hooks/use-row-selection';
import {
  useRemoveDocument,
  useSetDocumentStatus,
} from '@/hooks/use-document-request';
import { IDocumentInfo } from '@/interfaces/database/document';
import {
  hasManagePermissionPermission,
  hasReadPermission,
} from '@/ee/utils/permission-util';
import { cn } from '@/lib/utils';
import { downloadDatasetDocument } from '@/services/file-manager-service';
import { downloadFileFromBlob } from '@/utils/file-util';
import { Download, Eye, PenLine, Trash2 } from 'lucide-react';
import { omit } from 'lodash';
import { MouseEvent, useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { UseRenameDocumentShowType } from './use-rename-document';
import { isDocumentProcessing } from './utils';

type DatasetActionCellProps = {
  record: IDocumentInfo;
  showInfo: (record: IDocumentInfo) => void;
  datasetEditButtonDisabled?: boolean;
  documentEditButtonDisabled?: boolean;
  documentManageButtonDisabled?: boolean;
} & UseRenameDocumentShowType &
  Pick<UseRowSelectionType, 'setRowSelection'>;

export function DatasetActionCell({
  record,
  showInfo,
  showRenameModal,
  setRowSelection,
  datasetEditButtonDisabled,
  documentEditButtonDisabled,
  documentManageButtonDisabled,
}: DatasetActionCellProps) {
  const { t } = useTranslation();
  const { id, type } = record;
  const [menuOpen, setMenuOpen] = useState(false);
  const isRunning = isDocumentProcessing(record);
  const isVirtualDocument = type === DocumentType.Virtual;
  const canReadDocument = hasReadPermission(record.operator_permission ?? 0);
  const actionDisabled = isRunning || Boolean(datasetEditButtonDisabled);
  const enabled = record.status === '1';
  const statusLabel = enabled
    ? t('knowledgeDetails.enabledStatus')
    : t('knowledgeDetails.disabledStatus');
  const { actionClassName } = useDocumentActionCellOverrides();

  const { removeDocument } = useRemoveDocument();
  const { setDocumentStatus, loading: statusLoading } = useSetDocumentStatus();

  const handleStatusChange = useCallback(
    (status: boolean) => {
      void setDocumentStatus({
        status,
        documentId: id,
        datasetId: record.dataset_id,
      });
    },
    [id, record.dataset_id, setDocumentStatus],
  );

  const onDownloadDocument = useCallback(async () => {
    try {
      const ext = record.name.split('.').pop()?.toLowerCase() || 'bin';
      const response = await downloadDatasetDocument({
        datasetId: record.dataset_id,
        docId: id,
        ext,
      });
      const blob = new Blob([response.data], {
        type: response.data.type,
      });
      downloadFileFromBlob(blob, record.name);
    } catch (error) {
      console.error('Error downloading document:', error);
    }
  }, [id, record.dataset_id, record.name]);

  const handleRemove = useCallback(async () => {
    const code = await removeDocument(id);
    if (code === 0) {
      setRowSelection((prev) => omit(prev, [id]));
    }
  }, [id, removeDocument, setRowSelection]);

  const handleRename = useCallback(() => {
    showRenameModal(record);
  }, [record, showRenameModal]);

  const handleInfo = useCallback(() => {
    showInfo(record);
  }, [record, showInfo]);

  const handleKeepMenuOpen = useCallback((event: Event) => {
    event.preventDefault();
  }, []);

  const handleMenuItemClick = useCallback(
    (event: MouseEvent<HTMLDivElement>) => {
      event.stopPropagation();
    },
    [],
  );

  return (
    <div
      className={cn(
        'flex gap-2 items-center opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100',
        menuOpen && 'opacity-100',
        actionClassName,
      )}
    >
      <DocumentDrawingAction record={record} />
      <DropdownMenu open={menuOpen} onOpenChange={setMenuOpen}>
        <DropdownMenuTrigger asChild>
          <MoreButton aria-label={t('knowledgeDetails.action')} />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="min-w-40">
          <DropdownMenuLabel className="flex items-center justify-between gap-4 rounded-xl font-normal text-text-secondary transition-colors hover:bg-bg-card hover:text-text-primary">
            <span className="flex items-center gap-2">
              <span
                className={cn(
                  'size-1.5 rounded-full',
                  enabled ? 'bg-accent-primary' : 'bg-text-disabled',
                )}
              />
              {statusLabel}
            </span>
            <Switch
              checked={enabled}
              onCheckedChange={handleStatusChange}
              disabled={
                statusLoading ||
                isRunning ||
                Boolean(documentEditButtonDisabled)
              }
              aria-label={statusLabel}
            />
          </DropdownMenuLabel>
          <DropdownMenuItem
            justifyBetween={false}
            disabled={isRunning || Boolean(documentManageButtonDisabled)}
            onClick={handleRename}
          >
            <PenLine />
            {t('common.rename')}
          </DropdownMenuItem>
          <DropdownMenuItem
            justifyBetween={false}
            disabled={!canReadDocument}
            onClick={handleInfo}
          >
            <Eye />
            {t('knowledgeDetails.info')}
          </DropdownMenuItem>
          {isVirtualDocument || (
            <DropdownMenuItem
              justifyBetween={false}
              onClick={onDownloadDocument}
              disabled={isRunning || !canReadDocument}
            >
              <Download />
              {t('common.download')}
            </DropdownMenuItem>
          )}
          <DocumentPrivilegeAction
            record={record}
            disabled={
              !hasManagePermissionPermission(record.operator_permission ?? 0)
            }
          />
          <DropdownMenuSeparator />
          <ConfirmDeleteDialog
            onOk={handleRemove}
            title={t('deleteModal.delFile')}
            content={{
              title: t('common.deleteModalTitle'),
              node: (
                <ConfirmDeleteDialogNode
                  icon={<FileIcon name={record.name} className="shrink-0" />}
                  name={record.name}
                />
              ),
            }}
          >
            <DeleteDropdownMenuItem
              data-testid="document-delete"
              justifyBetween={false}
              disabled={actionDisabled}
              onSelect={handleKeepMenuOpen}
              onClick={handleMenuItemClick}
            >
              <Trash2 />
              {t('common.delete')}
            </DeleteDropdownMenuItem>
          </ConfirmDeleteDialog>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  );
}
