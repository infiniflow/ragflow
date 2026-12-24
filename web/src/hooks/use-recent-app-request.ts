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

import { IRecentApp } from '@/interfaces/database/recent-app';
import recentAppService from '@/services/recent-app-service';
import { useQuery } from '@tanstack/react-query';

export const enum RecentAppApiAction {
  FetchRecentApps = 'fetchRecentApps',
}

export const RecentAppKeys = {
  list: () => [RecentAppApiAction.FetchRecentApps] as const,
};

export const useFetchRecentApps = () => {
  const { data, isLoading } = useQuery<IRecentApp[], Error>({
    queryKey: RecentAppKeys.list(),
    // Recents reflect the latest edits, so drop the cache on unmount and
    // refetch whenever the home page is shown again.
    gcTime: 0,
    queryFn: async () => {
      const { data: response } = await recentAppService.listRecentApps();
      return response.data ?? [];
    },
  });

  return { recentApps: data, isLoading };
};
