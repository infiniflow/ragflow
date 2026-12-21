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

import { PillToggleGroup } from '@/components/pill-toggle-group';
import { useCallback, useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';
import { useActiveNavigation } from './app-sidebar/navigation';

// Page-level pill tabs for sidebar groups with sibling list pages
// (Context: Dataset/Memory, Application: Chat/Search).
export function NavGroupTabs() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { pageTab } = useActiveNavigation();

  const options = useMemo(
    () =>
      pageTab?.group.tabs.map((tab) => ({
        value: tab.path,
        label: t(tab.labelKey),
        icon: tab.icon ? <tab.icon className="size-4" /> : undefined,
      })) ?? [],
    [pageTab, t],
  );

  const handleTabChange = useCallback(
    (value: string) => {
      if (value !== pageTab?.activePath) {
        navigate(value);
      }
    },
    [navigate, pageTab],
  );

  if (!pageTab) {
    return null;
  }

  return (
    <PillToggleGroup
      options={options}
      value={pageTab.activePath}
      onChange={handleTabChange}
    />
  );
}
