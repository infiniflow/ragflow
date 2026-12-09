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
 *
 */

import { useTheme } from '@/components/theme-provider';
import { ThemeEnum } from '@/constants/common';
import { DEFAULT_TIMEZONE, TimezoneList } from '@/constants/setting';
import { useChangeLanguage } from '@/hooks/logic-hooks';
import {
  useFetchUserInfo,
  useSaveSetting,
} from '@/hooks/use-user-setting-request';
import { DEFAULT_LANGUAGE_CODE } from '@/locales/config';
import { useCallback } from 'react';

const normalizeTimezone = (tz: string | undefined): string => {
  if (!tz) return '';
  // Support both backend format "UTC+8\tAsia/Shanghai" and frontend format "GMT+08:00 Asia/Shanghai"
  const parts = tz.split(/\t|\s+/);
  const ianaName = parts.length > 1 ? parts[parts.length - 1] : tz;
  return TimezoneList.find((item) => item.id === ianaName)?.name ?? '';
};

export const usePreferences = () => {
  const { theme, setTheme } = useTheme();
  const {
    data: { timezone: savedTimezone, language = DEFAULT_LANGUAGE_CODE },
  } = useFetchUserInfo();
  const { saveSetting } = useSaveSetting();
  const changeLanguage = useChangeLanguage();

  const timezone = normalizeTimezone(savedTimezone) || DEFAULT_TIMEZONE?.name;

  const selectTheme = useCallback(
    (value: string) => {
      setTheme(value as ThemeEnum);
    },
    [setTheme],
  );

  const selectTimezone = useCallback(
    (value: string) => {
      saveSetting({ timezone: value });
    },
    [saveSetting],
  );

  return {
    theme,
    timezone,
    language,
    selectTheme,
    selectTimezone,
    changeLanguage,
  };
};
