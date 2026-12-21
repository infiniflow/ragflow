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

import {
  SecondarySidebar,
  SecondarySidebarMenu,
} from '@/components/secondary-sidebar';
import { useFilesSidebarExtraItems } from '@/ee/hooks/use-files-sidebar-extra-items';
import { Routes } from '@/routes';
import { LucideFolderOpen } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { useMatch } from 'react-router';

type FilesSidebarProps = {
  onCollapse: () => void;
  onMenuSelect: () => void;
};

export function FilesSidebar({ onCollapse, onMenuSelect }: FilesSidebarProps) {
  const { t } = useTranslation();
  const title = t('sidebar.library');
  const isAllFiles = Boolean(useMatch({ path: Routes.Files, end: true }));
  const extraItems = useFilesSidebarExtraItems();
  const hasActiveExtraItem = extraItems.some((item) => item.active);
  const items = [
    {
      key: Routes.Files,
      icon: <LucideFolderOpen className="size-4 shrink-0" />,
      label: t('fileManager.allFiles'),
      active: isAllFiles && !hasActiveExtraItem,
      to: Routes.Files,
      onSelect: onMenuSelect,
    },
    ...extraItems.map((item) => ({ ...item, onSelect: onMenuSelect })),
  ];

  return (
    <SecondarySidebar title={title} onCollapse={onCollapse}>
      <SecondarySidebarMenu items={items} navigationLabel={title} />
    </SecondarySidebar>
  );
}
