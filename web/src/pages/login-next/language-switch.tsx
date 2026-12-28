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

import { SelectWithSearch } from '@/components/originui/select-with-search';
import { changeLanguageAsync, supportedLanguages } from '@/locales/config';
import { useTranslation } from 'react-i18next';

const languageOptions = supportedLanguages.map(({ code, displayName }) => ({
  value: code,
  label: displayName,
}));

export function LanguageSwitch() {
  const { i18n } = useTranslation();

  return (
    <SelectWithSearch
      options={languageOptions}
      value={i18n.language}
      onChange={changeLanguageAsync}
      triggerClassName="h-8 w-fit border-0 !bg-transparent px-0 text-sm shadow-none hover:!bg-transparent focus-visible:!bg-transparent"
      testId="auth-language-switch"
      optionTestIdPrefix="auth-language-option-"
    />
  );
}
