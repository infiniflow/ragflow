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

import { SelectWithSearch } from '@/components/originui/select-with-search';
import { ThemeEnum } from '@/constants/common';
import { TimezoneList } from '@/constants/setting';
import { supportedLanguages } from '@/locales/config';
import { type FC, useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { useCapabilities } from '@/hooks/use-local-source';
import { AccountField } from '../components/account-field';
import { usePreferences } from './hooks/use-preferences';
import { WorkingDirectoryField } from './working-directory';

const SelectTriggerClassName = 'w-full border-0 bg-bg-input';

const TimezoneOptions = TimezoneList.map(({ name }) => ({
  value: name,
  label: name,
}));

const LanguageOptions = supportedLanguages.map(({ code, displayName }) => ({
  value: code,
  label: displayName,
}));

const PreferencesPage: FC = () => {
  const { t } = useTranslation('translation', { keyPrefix: 'setting' });
  const { t: tSidebar } = useTranslation();
  const {
    theme,
    timezone,
    language,
    selectTheme,
    selectTimezone,
    changeLanguage,
  } = usePreferences();
  const { capabilities } = useCapabilities();

  const themeOptions = useMemo(
    () => [
      { value: ThemeEnum.Dark, label: tSidebar('sidebar.darkTheme') },
      { value: ThemeEnum.Light, label: tSidebar('sidebar.lightTheme') },
      { value: ThemeEnum.System, label: tSidebar('sidebar.systemTheme') },
    ],
    [tSidebar],
  );

  return (
    <article className="h-full w-full min-w-0 overflow-y-auto">
      <h2 className="text-2xl font-medium text-text-primary">
        {t('preferences')}
      </h2>

      <div className="mt-12 space-y-11">
        <AccountField
          label={tSidebar('sidebar.theme')}
          controlId="preferences-theme"
        >
          <SelectWithSearch
            options={themeOptions}
            value={theme}
            onChange={selectTheme}
            triggerId="preferences-theme"
            triggerClassName={SelectTriggerClassName}
          />
        </AccountField>

        <AccountField label={t('timezone')} controlId="preferences-timezone">
          <SelectWithSearch
            options={TimezoneOptions}
            value={timezone}
            onChange={selectTimezone}
            triggerId="preferences-timezone"
            triggerClassName={SelectTriggerClassName}
          />
        </AccountField>

        <AccountField
          label={t('displayLanguage')}
          controlId="preferences-display-language"
        >
          <SelectWithSearch
            options={LanguageOptions}
            value={language}
            onChange={changeLanguage}
            triggerId="preferences-display-language"
            triggerClassName={SelectTriggerClassName}
          />
        </AccountField>

        {/* The working directory is a desktop-build concept: the server build
            reports desktop=false and never renders it. */}
        {capabilities.desktop && <WorkingDirectoryField />}
      </div>
    </article>
  );
};

export default PreferencesPage;
