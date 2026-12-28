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
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from '@/components/ui/alert-dialog';

import { DialogProps } from '@radix-ui/react-dialog';
import { Loader2, X } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { RAGFlowAvatar } from './ragflow-avatar';
import { Separator } from './ui/separator';

interface IProps {
  title?: string;
  onOk?: (...args: any[]) => any;
  onCancel?: (...args: any[]) => any;
  hidden?: boolean;
  content?: {
    title?: string;
    node?: React.ReactNode;
  };
  okButtonText?: string;
  cancelButtonText?: string;
  confirmLoading?: boolean;
  testId?: string;
  confirmButtonTestId?: string;
  cancelButtonTestId?: string;
}

export function ConfirmDeleteDialog({
  children,
  title,
  onOk,
  onCancel,
  hidden = false,
  onOpenChange,
  open,
  defaultOpen,
  content,
  okButtonText,
  cancelButtonText,
  confirmLoading = false,
  testId,
  confirmButtonTestId,
  cancelButtonTestId,
}: IProps & DialogProps) {
  const { t } = useTranslation();

  if (hidden) {
    return children || <></>;
  }

  return (
    <AlertDialog
      onOpenChange={onOpenChange}
      open={open}
      defaultOpen={defaultOpen}
    >
      {children && <AlertDialogTrigger asChild>{children}</AlertDialogTrigger>}

      <AlertDialogContent
        onSelect={(e) => e.preventDefault()}
        onClick={(e) => e.stopPropagation()}
        className="bg-bg-base"
        data-testid={testId ?? 'confirm-delete-dialog'}
      >
        <AlertDialogHeader className="space-y-5">
          <AlertDialogTitle>
            {title ?? t('common.deleteModalTitle')}
            <AlertDialogCancel
              onClick={onCancel}
              disabled={confirmLoading}
              className="border-none bg-transparent hover:border-none hover:bg-transparent absolute right-3 top-3 hover:text-text-primary"
            >
              <X size={16} />
            </AlertDialogCancel>
          </AlertDialogTitle>
          {content && (
            <>
              <Separator className="w-[calc(100%+48px)] -translate-x-6"></Separator>
              <AlertDialogDescription asChild className="mt-5">
                <div>
                  <div className="flex flex-col gap-2 text-base mb-10 px-5 [overflow-wrap:anywhere]">
                    <div className="text-text-primary">
                      {content.title || t('common.deleteModalTitle')}
                    </div>
                    {content.node}
                  </div>
                </div>
              </AlertDialogDescription>
            </>
          )}
        </AlertDialogHeader>
        <AlertDialogFooter className="px-5 flex items-center">
          <AlertDialogCancel
            onClick={onCancel}
            disabled={confirmLoading}
            data-testid={
              cancelButtonTestId ?? 'confirm-delete-dialog-cancel-btn'
            }
          >
            {cancelButtonText || t('common.cancel')}
          </AlertDialogCancel>
          <AlertDialogAction
            className="bg-state-error text-text-primary hover:text-text-primary hover:bg-state-error"
            onClick={onOk}
            disabled={confirmLoading}
            data-testid={
              confirmButtonTestId ?? 'confirm-delete-dialog-confirm-btn'
            }
          >
            {confirmLoading && (
              <Loader2
                className="mr-2 size-4 animate-spin"
                aria-hidden="true"
              />
            )}
            {okButtonText || t('common.delete')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

export const ConfirmDeleteDialogNode = ({
  avatar,
  icon,
  name,
  warnText,
  children,
}: {
  avatar?: { avatar?: string; name?: string; isPerson?: boolean };
  icon?: React.ReactNode;
  name?: string;
  warnText?: string;
  children?: React.ReactNode;
}) => {
  return (
    <div className="flex flex-col gap-2.5">
      {(avatar || icon || name) && (
        <div className="flex items-center border-0.5 text-text-secondary border-border-button rounded-lg px-3 py-4">
          {avatar && (
            <RAGFlowAvatar
              className="w-8 h-8"
              avatar={avatar.avatar}
              isPerson={avatar.isPerson}
              name={avatar.name}
            />
          )}
          {(icon || name) && (
            <div className="ml-3 flex min-w-0 items-center gap-2">
              {icon}
              {name && <span className="min-w-0 break-all">{name}</span>}
            </div>
          )}
        </div>
      )}
      {warnText && <div className="text-state-error text-xs">{warnText}</div>}
      {children}
    </div>
  );
};
