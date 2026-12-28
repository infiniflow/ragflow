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

import { cn } from '@/lib/utils';
import { ArrowLeft, LucidePanelLeftClose } from 'lucide-react';
import { ComponentPropsWithoutRef } from 'react';
import { useTranslation } from 'react-i18next';
import { TruncatedText } from './truncated-text';
import { Button } from './ui/button';

export function SidebarHeader({
  className,
  children,
  ...props
}: ComponentPropsWithoutRef<'header'>) {
  return (
    <header
      className={cn('flex h-12 shrink-0 items-center gap-2', className)}
      {...props}
    >
      {children}
    </header>
  );
}

interface SecondarySidebarHeaderProps {
  title: string;
  onBack?: () => void;
  onCollapse?: () => void;
}

export function SecondarySidebarHeader({
  title,
  onBack,
  onCollapse,
}: SecondarySidebarHeaderProps) {
  const { t } = useTranslation();

  return (
    <SidebarHeader className="h-11 px-3">
      {onBack && (
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={t('common.back')}
          title={t('common.back')}
          onClick={onBack}
        >
          <ArrowLeft className="size-4" />
        </Button>
      )}
      <TruncatedText
        as="h2"
        className="min-w-0 flex-1 truncate text-[12.5px] font-semibold text-text-primary"
        tooltip={title}
      >
        {title}
      </TruncatedText>
      {onCollapse && (
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={t('sidebar.collapseSidebar')}
          title={t('sidebar.collapseSidebar')}
          onClick={onCollapse}
          className="translate-x-1"
        >
          <LucidePanelLeftClose className="size-4" />
        </Button>
      )}
    </SidebarHeader>
  );
}
