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
import { Plus } from 'lucide-react';
import { MouseEvent, useCallback } from 'react';
import { useTranslation } from 'react-i18next';

type GroupTemplateSwitcherProps = {
  templates: { id?: string; name?: string; kind?: string }[];
  kindOptions: { label: string; value: string }[];
  selectedIndex: number;
  canAdd: boolean;
  canRemove: boolean;
  onSelect: (index: number) => void;
  onAdd: () => void;
  onRemove: () => void;
};

export function GroupTemplateSwitcher({
  templates,
  kindOptions,
  selectedIndex,
  canAdd,
  canRemove,
  onSelect,
  onAdd,
  onRemove,
}: GroupTemplateSwitcherProps) {
  const { t } = useTranslation();

  const handleSelect = useCallback(
    (event: MouseEvent<HTMLButtonElement>) => {
      const index = Number(event.currentTarget.dataset.index);
      if (Number.isInteger(index)) {
        onSelect(index);
      }
    },
    [onSelect],
  );

  return (
    <div className="flex items-center gap-2 flex-wrap pb-3">
      {templates.map((template, index) => {
        const label =
          template.name?.trim() ||
          kindOptions.find((option) => option.value === template.kind)?.label ||
          String(index + 1);
        return (
          <Button
            key={template.id || `${template.kind}-${index}`}
            type="button"
            size="sm"
            variant={index === selectedIndex ? 'default' : 'outline'}
            className="max-w-48"
            data-index={index}
            aria-pressed={index === selectedIndex}
            onClick={handleSelect}
          >
            <TruncatedText as="span" className="truncate" tooltip={label}>
              {label}
            </TruncatedText>
          </Button>
        );
      })}
      <Button
        type="button"
        size="sm"
        variant="outline"
        disabled={!canAdd}
        onClick={onAdd}
      >
        <Plus />
        {t('common.add')}
      </Button>
      <Button
        type="button"
        size="sm"
        variant="danger"
        className="ml-auto"
        disabled={!canRemove}
        onClick={onRemove}
      >
        {t('common.remove')}
      </Button>
    </div>
  );
}
