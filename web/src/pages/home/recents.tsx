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

import { CardContainer } from '@/components/card-container';
import { HomeCard } from '@/components/home-card';
import { Skeleton } from '@/components/ui/skeleton';
import { AgentCategory } from '@/constants/agent';
import { IS_DESKTOP_BUILD } from '@/constants/build-target';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import { useFetchRecentApps } from '@/hooks/use-recent-app-request';
import { IRecentApp, RecentAppType } from '@/interfaces/database/recent-app';
import { useCallback, useMemo } from 'react';
import { useTranslation } from 'react-i18next';

interface RecentCardProps {
  recent: IRecentApp;
  onOpen: (recent: IRecentApp) => void;
}

function RecentCard({ recent, onOpen }: RecentCardProps) {
  const handleOpen = useCallback(() => {
    onOpen(recent);
  }, [onOpen, recent]);

  return (
    <HomeCard
      testId={`recent-card-${recent.id}`}
      data={{
        name: recent.name ?? '',
        description: recent.description,
        avatar: recent.avatar,
        update_time: recent.update_time,
      }}
      onClick={handleOpen}
      moreDropdown={null}
    />
  );
}

const SkeletonCardCount = 3;

export function Recents() {
  const { t } = useTranslation();
  const {
    navigateToAgent,
    navigateToChat,
    navigateToDataset,
    navigateToMemory,
    navigateToSearch,
  } = useNavigatePage();
  const { recentApps: allRecentApps, isLoading } = useFetchRecentApps();
  const recentApps = useMemo(
    () =>
      IS_DESKTOP_BUILD
        ? allRecentApps?.filter((app) => app.type !== RecentAppType.Agent)
        : allRecentApps,
    [allRecentApps],
  );

  const handleOpen = useCallback(
    (recent: IRecentApp) => {
      switch (recent.type) {
        case RecentAppType.Dataset:
          navigateToDataset(recent.id)();
          break;
        case RecentAppType.Memory:
          navigateToMemory(recent.id)();
          break;
        case RecentAppType.Chat:
          navigateToChat(recent.id)();
          break;
        case RecentAppType.Search:
          navigateToSearch(recent.id)();
          break;
        case RecentAppType.Agent:
          navigateToAgent(recent.id, AgentCategory.AgentCanvas)();
          break;
      }
    },
    [
      navigateToAgent,
      navigateToChat,
      navigateToDataset,
      navigateToMemory,
      navigateToSearch,
    ],
  );

  return (
    <section aria-labelledby="home-recents-title">
      <header>
        <h2
          id="home-recents-title"
          className="mb-2.5 text-2xl font-semibold leading-8"
        >
          {t('home.recents')}
        </h2>
      </header>

      {isLoading && (
        <CardContainer className="gap-4">
          {Array.from({ length: SkeletonCardCount }, (_, index) => (
            <Skeleton key={index} className="h-24 rounded-xl" />
          ))}
        </CardContainer>
      )}

      {!isLoading && (recentApps?.length ?? 0) > 0 && (
        <CardContainer className="gap-4">
          {recentApps?.map((recent) => (
            <RecentCard key={recent.id} recent={recent} onOpen={handleOpen} />
          ))}
        </CardContainer>
      )}

      {!isLoading && (recentApps?.length ?? 0) === 0 && (
        <p className="text-sm text-text-secondary">{t('home.noRecents')}</p>
      )}
    </section>
  );
}
