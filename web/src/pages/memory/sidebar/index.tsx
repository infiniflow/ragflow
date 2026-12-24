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
import { useDetailSidebarNavigation } from '@/hooks/logic-hooks/navigate-hooks';
import { useSecondPathName } from '@/hooks/route-hook';
import { Routes } from '@/routes';
import { MemoryStick, Settings } from 'lucide-react';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router';
import { useFetchMemoryBaseConfiguration } from '../hooks/use-memory-setting';

type MemorySidebarProps = {
  onCollapse: () => void;
  onMenuSelect: () => void;
};

export function MemorySidebar({
  onCollapse,
  onMenuSelect,
}: MemorySidebarProps) {
  const pathName = useSecondPathName();
  const { id } = useParams();
  const { data } = useFetchMemoryBaseConfiguration();
  const { t } = useTranslation();
  const { locationState, onBack } = useDetailSidebarNavigation(Routes.Memories);

  const items = useMemo(
    () =>
      [
        {
          icon: <MemoryStick className="size-4 shrink-0" />,
          label: t('memory.sideBar.messages'),
          key: Routes.MemoryMessage,
        },
        {
          icon: <Settings className="size-4 shrink-0" />,
          label: t('common.configuration'),
          key: Routes.MemorySetting,
        },
      ].map((item) => ({
        ...item,
        active: `/${pathName}` === item.key,
        to: `${Routes.Memory}${item.key}/${id}`,
        state: locationState,
        onSelect: onMenuSelect,
      })),
    [id, locationState, onMenuSelect, pathName, t],
  );

  return (
    <SecondarySidebar title={data.name} onBack={onBack} onCollapse={onCollapse}>
      <SecondarySidebarMenu items={items} navigationLabel={data.name} />
    </SecondarySidebar>
  );
}
