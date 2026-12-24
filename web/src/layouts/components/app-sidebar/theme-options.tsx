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

import { useTheme } from '@/components/theme-provider';
import {
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
} from '@/components/ui/dropdown-menu';
import { ThemeEnum } from '@/constants/common';
import {
  LucideMonitor,
  LucideMoon,
  LucidePalette,
  LucideSun,
} from 'lucide-react';
import { useCallback } from 'react';
import { useTranslation } from 'react-i18next';

const ThemeOptionClassName =
  'size-6 justify-center p-0 text-text-secondary data-[state=checked]:bg-bg-card data-[state=checked]:text-text-primary [&>span]:hidden';

export function ThemeOptions() {
  const { t } = useTranslation();
  const { theme, setTheme } = useTheme();

  const selectTheme = useCallback(
    (value: string) => {
      setTheme(value as ThemeEnum);
    },
    [setTheme],
  );

  return (
    <div className="flex items-center gap-2 rounded-sm px-3 py-1.5 text-sm text-text-secondary">
      <LucidePalette className="size-3.5 shrink-0" />
      <span className="me-auto">{t('sidebar.theme')}</span>
      <DropdownMenuRadioGroup
        className="flex items-center gap-1"
        aria-label={t('sidebar.theme')}
        value={theme}
        onValueChange={selectTheme}
      >
        <DropdownMenuRadioItem
          value={ThemeEnum.Dark}
          aria-label={t('sidebar.darkTheme')}
          className={ThemeOptionClassName}
        >
          <LucideMoon className="size-3" />
        </DropdownMenuRadioItem>
        <DropdownMenuRadioItem
          value={ThemeEnum.Light}
          aria-label={t('sidebar.lightTheme')}
          className={ThemeOptionClassName}
        >
          <LucideSun className="size-3" />
        </DropdownMenuRadioItem>
        <DropdownMenuRadioItem
          value={ThemeEnum.System}
          aria-label={t('sidebar.systemTheme')}
          className={ThemeOptionClassName}
        >
          <LucideMonitor className="size-3" />
        </DropdownMenuRadioItem>
      </DropdownMenuRadioGroup>
    </div>
  );
}
