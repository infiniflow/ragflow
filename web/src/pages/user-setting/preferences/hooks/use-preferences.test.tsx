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

import { act, renderHook } from '@testing-library/react';
import { useTheme } from '@/components/theme-provider';
import { ThemeEnum } from '@/constants/common';
import { DEFAULT_TIMEZONE, TimezoneList } from '@/constants/setting';
import { useChangeLanguage } from '@/hooks/logic-hooks';
import {
  useFetchUserInfo,
  useSaveSetting,
} from '@/hooks/use-user-setting-request';
import { usePreferences } from './use-preferences';

jest.mock('@/components/theme-provider', () => ({
  useTheme: jest.fn(),
}));

jest.mock('@/hooks/logic-hooks', () => ({
  useChangeLanguage: jest.fn(),
}));

jest.mock('@/hooks/use-user-setting-request', () => ({
  useFetchUserInfo: jest.fn(),
  useSaveSetting: jest.fn(),
}));

const ShanghaiTimezone = TimezoneList.find((tz) => tz.id === 'Asia/Shanghai')!;

const setupHook = (userInfo: Record<string, unknown>) => {
  const setTheme = jest.fn();
  const saveSetting = jest.fn();
  const changeLanguage = jest.fn();
  jest.mocked(useTheme).mockReturnValue({
    theme: ThemeEnum.Light,
    resolvedTheme: ThemeEnum.Light,
    setTheme,
  });
  jest.mocked(useFetchUserInfo).mockReturnValue({
    data: userInfo,
    loading: false,
  } as never);
  jest
    .mocked(useSaveSetting)
    .mockReturnValue({ data: 0, loading: false, saveSetting });
  jest.mocked(useChangeLanguage).mockReturnValue(changeLanguage);

  const { result } = renderHook(() => usePreferences());

  return { ...result.current, setTheme, saveSetting, changeLanguage };
};

describe('usePreferences', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('shows the backend time zone by its IANA name', () => {
    const { timezone } = setupHook({ timezone: 'UTC+8\tAsia/Shanghai' });

    expect(timezone).toBe(ShanghaiTimezone.name);
  });

  it('falls back to the browser time zone when none is saved', () => {
    expect(DEFAULT_TIMEZONE).toBeDefined();

    const { timezone } = setupHook({ timezone: '' });

    expect(timezone).toBe(DEFAULT_TIMEZONE.name);
  });

  it('keeps the stored theme and the normalized display language', () => {
    const { theme, language } = setupHook({ language: 'en' });

    expect(theme).toBe(ThemeEnum.Light);
    expect(language).toBe('en');
  });

  it('switches the theme without calling the user settings API', () => {
    const { selectTheme, setTheme, saveSetting } = setupHook({});

    act(() => {
      selectTheme(ThemeEnum.System);
    });

    expect(setTheme).toHaveBeenCalledWith(ThemeEnum.System);
    expect(saveSetting).not.toHaveBeenCalled();
  });

  it('saves the selected time zone', () => {
    const { selectTimezone, saveSetting } = setupHook({});

    act(() => {
      selectTimezone(ShanghaiTimezone.name);
    });

    expect(saveSetting).toHaveBeenCalledWith({
      timezone: ShanghaiTimezone.name,
    });
  });
});
