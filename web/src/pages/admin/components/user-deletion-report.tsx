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
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from '@/components/ui/accordion';
import { Table, TableBody, TableCell, TableRow } from '@/components/ui/table';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { useQuery } from '@tanstack/react-query';
import type { ReactNode } from 'react';
import type { UserDeletionScan } from '@/interfaces/database/user-deletion';
import { formatFileSize } from '@/utils/common-util';
import { useTranslation } from 'react-i18next';

export function UserDeletionReport({ report }: { report: UserDeletionScan }) {
  const { t } = useTranslation();
  const groups = [
    {
      label: t('admin.deletionScan.sql'),
      countLabel: t('admin.deletionScan.rows'),
      usage: report.sql,
    },
    {
      label: t('admin.deletionScan.s3'),
      countLabel: t('admin.deletionScan.objects'),
      usage: report.s3,
    },
    {
      label: t('admin.deletionScan.es'),
      countLabel: t('admin.deletionScan.documents'),
      usage: report.es,
    },
  ];
  return (
    <div className="space-y-3">
      <Accordion type="multiple">
        {groups.map(({ label, countLabel, usage }) => (
          <AccordionItem key={label} value={label}>
            <AccordionTrigger>
              <span>
                {usage.resource_count} {label} · {usage.count.toLocaleString()}{' '}
                {countLabel} · {formatFileSize(usage.bytes)}
              </span>
            </AccordionTrigger>
            <AccordionContent>
              <Table rootClassName="max-h-48">
                <TableBody>
                  {usage.resources?.map((resource) => (
                    <TableRow key={resource.name}>
                      <TableCell title={resource.name} className="break-all">
                        {resource.name}
                      </TableCell>
                      <TableCell className="whitespace-nowrap text-right">
                        {resource.count.toLocaleString()}
                      </TableCell>
                      <TableCell className="whitespace-nowrap text-right">
                        {formatFileSize(resource.bytes)}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </AccordionContent>
          </AccordionItem>
        ))}
      </Accordion>
      <p className="text-xs text-text-secondary">
        {t('admin.deletionScan.sizeEstimate')}
      </p>
      {report.engine !== 'elasticsearch' && (
        <p className="text-xs text-text-secondary">
          {t('admin.deletionScan.engineUnavailable', { engine: report.engine })}
        </p>
      )}
    </div>
  );
}

const UserDeletionKeys = {
  scan: (userId?: string) => ['admin/user-deletion-scan', userId] as const,
};

interface UserDeletionDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  user?: { id: string; email: string } | null;
  scanUser: (id: string) => Promise<UserDeletionScan>;
  onConfirm: (id: string) => void;
  pending: boolean;
  error?: Error | null;
  children?: ReactNode;
}

export function UserDeletionDialog({
  open,
  onOpenChange,
  user,
  scanUser,
  onConfirm,
  pending,
  error,
  children,
}: UserDeletionDialogProps) {
  const { t } = useTranslation();
  const scan = useQuery({
    queryKey: UserDeletionKeys.scan(user?.id),
    queryFn: () => scanUser(user!.id),
    enabled: open && !!user,
    retry: false,
    refetchOnMount: 'always',
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(value) => {
        if (!pending) onOpenChange(value);
      }}
    >
      <DialogContent className="max-w-2xl max-h-[90vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t('admin.deleteUser')}</DialogTitle>
        </DialogHeader>
        <section className="px-6">
          <DialogDescription>
            {t('admin.deleteUserConfirmation')}
          </DialogDescription>
          <div className="rounded-lg mt-6 mb-4 p-4 border-0.5 border-border-button break-all">
            {user?.email}
          </div>
          {scan.isFetching && <p>{t('admin.deletionScan.scanning')}</p>}
          {!scan.isFetching && scan.data && (
            <UserDeletionReport report={scan.data} />
          )}
          {scan.isError && (
            <div className="space-y-2">
              <p className="break-words text-state-error" role="alert">
                {scan.error.message}
              </p>
              <Button variant="outline" onClick={() => scan.refetch()}>
                {t('admin.deletionScan.retry')}
              </Button>
            </div>
          )}
          {children}
          {error && (
            <p role="alert" className="mt-3 break-words text-state-error">
              {error.message}
            </p>
          )}
        </section>
        <DialogFooter className="gap-4 px-6 py-4">
          <Button
            className="px-4 h-10 dark:border-border-button"
            variant="outline"
            onClick={() => onOpenChange(false)}
            disabled={pending}
          >
            {t('admin.cancel')}
          </Button>
          <Button
            className="px-4 h-10"
            variant="destructive"
            onClick={() => user && onConfirm(user.id)}
            disabled={pending || !scan.isSuccess || scan.isFetching}
            loading={pending}
          >
            {t('admin.delete')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
