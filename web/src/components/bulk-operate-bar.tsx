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
import { Card, CardContent } from '@/components/ui/card';
import { cn } from '@/lib/utils';
import { BrushCleaning } from 'lucide-react';
import { ReactNode, useId } from 'react';
import { useTranslation } from 'react-i18next';
import {
  ConfirmDeleteDialog,
  ConfirmDeleteDialogNode,
} from './confirm-delete-dialog';
import { Separator } from './ui/separator';

export type BulkOperateItemType = {
  id: string;
  label: ReactNode;
  icon: ReactNode;
  onClick(): void;
  /**
   * A blocked bulk action: rendered disabled rather than hidden, with `title`
   * saying why. A disappeared button reads as a bug; a disabled one reads as a
   * rule.
   */
  disabled?: boolean;
  title?: string;
};

type BulkOperateBarProps = {
  list: BulkOperateItemType[];
  count: number;
  className?: string;
  unit?: string;
};

export function BulkOperateBar({
  list,
  count,
  className,
  unit,
}: BulkOperateBarProps) {
  const { t } = useTranslation();
  const ariaDescriptionId = useId();

  return (
    <Card
      className={cn(
        'absolute inset-x-0 bottom-0 z-10 mx-auto w-fit max-w-[calc(100%-2.5rem)] rounded-full border border-default bg-bg-base shadow-[0_4px_4px_0_rgba(0,0,0,0.25)]',
        className,
      )}
      role="menu"
      aria-label={t('common.bulkOperate')}
      aria-describedby={ariaDescriptionId}
    >
      {/* A native scrollbar is not clipped by the rounded border, so the
          scroller is inset horizontally to keep the scrollbar inside the
          pill. */}
      <CardContent className="px-[30px] py-0">
        <div className="overflow-x-auto scrollbar-thin py-4">
          <div className="flex items-center gap-6">
            <div className="flex shrink-0 items-center gap-6">
              <p
                id={ariaDescriptionId}
                className="text-sm text-text-secondary flex items-center gap-2 whitespace-nowrap"
              >
                {t('common.selected')}: {count}{' '}
                {unit ?? t('knowledgeDetails.files')}
                <BrushCleaning className="size-[1em]" />
              </p>

              <Separator
                orientation={'vertical'}
                className="h-[1em]"
              ></Separator>
            </div>

            <ul className="flex shrink-0 gap-3">
              {list.map((x) => {
                const isDeleteItem = x.id === 'delete';

                const buttonEl = (
                  <Button
                    variant={isDeleteItem ? 'danger' : 'outline'}
                    className="rounded-full"
                    disabled={x.disabled}
                    title={x.title}
                    onClick={isDeleteItem ? () => {} : x.onClick}
                    role="menuitem"
                  >
                    {x.icon} {x.label}
                  </Button>
                );

                return (
                  <li key={x.id}>
                    {isDeleteItem ? (
                      <ConfirmDeleteDialog
                        key="deleteModal"
                        onOk={x.onClick}
                        title={
                          unit
                            ? t('common.delete') + ' ' + unit
                            : t('deleteModal.delFiles')
                        }
                        content={{
                          title: t('common.deleteThem'),
                          node: (
                            <ConfirmDeleteDialogNode
                              name={`${unit ? t('common.selected') + ' ' + count + ' ' + unit : t('deleteModal.delFilesContent', { count })}`}
                            />
                          ),
                        }}
                      >
                        {buttonEl}
                      </ConfirmDeleteDialog>
                    ) : (
                      buttonEl
                    )}
                  </li>
                );
              })}
            </ul>
          </div>
        </div>
      </CardContent>
    </Card>
  );
}
