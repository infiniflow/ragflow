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

import { TruncatedText } from '@/components/truncated-text';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Plus } from 'lucide-react';
import { type MouseEvent, type ReactNode, useCallback } from 'react';
import { useTranslation } from 'react-i18next';

type AvailableIntegrationCardProps = {
  icon: ReactNode;
  name: string;
  description?: string;
  onAdd: () => void;
};

export function AvailableIntegrationCard({
  icon,
  name,
  description,
  onAdd,
}: AvailableIntegrationCardProps) {
  const { t } = useTranslation();

  const handleButtonClick = useCallback(
    (event: MouseEvent<HTMLButtonElement>) => {
      event.stopPropagation();
      onAdd();
    },
    [onAdd],
  );

  return (
    <Card
      as="article"
      className="group flex size-full cursor-pointer items-center gap-2.5 rounded-3xl bg-transparent p-5 hover:bg-bg-input hover:shadow-md focus-within:bg-bg-input"
      onClick={onAdd}
    >
      <span className="w-6 shrink-0">{icon}</span>

      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <TruncatedText
          as="h3"
          className="truncate text-base text-text-primary"
          tooltip={name}
        >
          {name}
        </TruncatedText>
        {description && (
          <TruncatedText
            className="truncate text-xs text-text-secondary"
            tooltip={description}
          >
            {description}
          </TruncatedText>
        )}
      </div>

      <Button
        variant="ghost"
        size="icon-sm"
        className="ml-auto shrink-0 self-center pointer-events-none opacity-0 transition-opacity group-hover:pointer-events-auto group-hover:opacity-100 group-focus-within:pointer-events-auto group-focus-within:opacity-100"
        aria-label={t('setting.add')}
        onClick={handleButtonClick}
      >
        <Plus className="size-4" />
      </Button>
    </Card>
  );
}
