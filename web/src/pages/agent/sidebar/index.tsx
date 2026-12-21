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
import { AgentCategory, AgentQuery } from '@/constants/agent';
import {
  getAgentsListPath,
  useDetailSidebarNavigation,
} from '@/hooks/logic-hooks/navigate-hooks';
import { Routes } from '@/routes';
import {
  ClipboardClock,
  LucideFrame,
  LucideMessageSquareMore,
  LucideSettings,
} from 'lucide-react';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { useMatch, useParams, useSearchParams } from 'react-router';
import { useIsPipeline } from '../hooks/use-is-pipeline';

enum AgentMenuKey {
  Canvas = 'canvas',
  VersionHistory = 'version-history',
  Launch = 'launch',
  Setting = 'setting',
}

type AgentSidebarProps = {
  title: string;
  onCollapse: () => void;
  onMenuSelect: () => void;
};

export function AgentSidebar({
  title,
  onCollapse,
  onMenuSelect,
}: AgentSidebarProps) {
  const { t } = useTranslation();
  const { id } = useParams();
  const [searchParams] = useSearchParams();
  const isPipeline = useIsPipeline();
  const { locationState, onBack } = useDetailSidebarNavigation(
    getAgentsListPath(isPipeline ? AgentCategory.DataflowCanvas : undefined),
  );
  const isCanvas = Boolean(
    useMatch({ path: `${Routes.Agent}/:id`, end: true }),
  );
  const isLaunch = Boolean(useMatch({ path: Routes.AgentExplore, end: true }));
  const isVersionHistory = Boolean(
    useMatch({ path: Routes.AgentVersionHistory, end: true }),
  );
  const isSetting = Boolean(useMatch({ path: Routes.AgentSetting, end: true }));

  const items = useMemo(() => {
    const category = searchParams.get(AgentQuery.Category);
    const search = category
      ? `?${new URLSearchParams({ [AgentQuery.Category]: category }).toString()}`
      : '';
    const list = [
      {
        key: AgentMenuKey.Canvas,
        icon: <LucideFrame className="size-4 shrink-0" />,
        label: t('flow.canvas'),
        path: `${Routes.Agent}/${id}`,
        active: isCanvas,
      },
    ];

    if (!isPipeline) {
      list.push({
        key: AgentMenuKey.Launch,
        icon: <LucideMessageSquareMore className="size-4 shrink-0" />,
        label: t('explore.title'),
        path: `${Routes.Agent}/${id}/explore`,
        active: isLaunch,
      });
    }

    list.push({
      key: AgentMenuKey.VersionHistory,
      icon: <ClipboardClock className="size-4 shrink-0" />,
      label: t('flow.historyVersion'),
      path: `${Routes.Agent}/${id}/version-history`,
      active: isVersionHistory,
    });

    list.push({
      key: AgentMenuKey.Setting,
      icon: <LucideSettings className="size-4 shrink-0" />,
      label: t('flow.setting'),
      path: `${Routes.Agent}/${id}/setting`,
      active: isSetting,
    });

    return list.map((item) => ({
      ...item,
      to: { pathname: item.path, search },
      state: locationState,
      onSelect: onMenuSelect,
    }));
  }, [
    id,
    isCanvas,
    isLaunch,
    isPipeline,
    isSetting,
    isVersionHistory,
    locationState,
    onMenuSelect,
    searchParams,
    t,
  ]);

  return (
    <SecondarySidebar title={title} onBack={onBack} onCollapse={onCollapse}>
      <SecondarySidebarMenu items={items} navigationLabel={title} />
    </SecondarySidebar>
  );
}
