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

import { IS_DESKTOP_BUILD } from '@/constants/build-target';
import { IAgentVersionCatalogItem } from '@/interfaces/database/agent';
import { ModelResourceAccessUserIdContext } from '@/hooks/use-llm-request';
import agentService from '@/services/agent-service';
import { useQuery } from '@tanstack/react-query';
import { useContext } from 'react';

export const PipelineVersionKeys = {
  catalog: (accessUserId?: string | null) =>
    accessUserId
      ? (['pipelineVersionCatalog', 'dataflow', accessUserId] as const)
      : (['pipelineVersionCatalog', 'dataflow'] as const),
};

export function useFetchPipelineVersionCatalog(
  enabled = true,
  requestedAccessUserId?: string,
) {
  const contextAccessUserId = useContext(ModelResourceAccessUserIdContext);
  const accessUserId = requestedAccessUserId ?? contextAccessUserId;
  const {
    data,
    isFetching: loading,
    isError,
  } = useQuery({
    queryKey: PipelineVersionKeys.catalog(accessUserId),
    enabled:
      !IS_DESKTOP_BUILD &&
      enabled &&
      accessUserId !== null &&
      accessUserId !== '',
    staleTime: 60_000,
    gcTime: 5 * 60_000,
    queryFn: async (): Promise<IAgentVersionCatalogItem[]> => {
      const { data } = await agentService.listAgentVersions(
        {
          params: {
            category: 'dataflow',
            ...(accessUserId ? { access_user_id: accessUserId } : {}),
          },
        },
        true,
      );
      if (data?.code !== 0) throw new Error(data?.message);
      return data.data ?? [];
    },
  });

  return {
    data: IS_DESKTOP_BUILD ? [] : data,
    loading:
      !IS_DESKTOP_BUILD &&
      (loading || accessUserId === null || accessUserId === ''),
    isError: IS_DESKTOP_BUILD ? false : isError,
  };
}

export function useFetchPipelineVersionList(
  pipelineId?: string,
  accessUserId?: string,
) {
  const { data, loading, isError } = useFetchPipelineVersionCatalog(
    !!pipelineId,
    accessUserId,
  );
  return {
    data:
      pipelineId && data
        ? (data.find((pipeline) => pipeline.id === pipelineId)?.versions ?? [])
        : undefined,
    loading,
    isError,
  };
}
