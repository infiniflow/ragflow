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
import { ISystemConfig } from '@/interfaces/database/system';
import userService from '@/services/user-service';
import { useQuery } from '@tanstack/react-query';

export const SystemConfigKeys = {
  config: () => ['systemConfig'] as const,
};

/**
 * Hook to fetch system configuration including register enable status
 * @returns System configuration with loading status
 */
export const useSystemConfig = () => {
  const { data, isLoading } = useQuery<ISystemConfig>({
    queryKey: SystemConfigKeys.config(),
    queryFn: async () => {
      const { data = {} } = await userService.getSystemConfig();
      return (
        data.data || {
          registerEnabled: 1,
          chatChannelsEnabled: true,
          dataSourceSyncEnabled: true,
          emailVerificationEnabled: false,
        }
      ); // Default to enabling registration and optional features, no email verification
    },
  });

  return { config: data, loading: isLoading };
};

export const useFeatureFlags = () => {
  const { config, loading } = useSystemConfig();
  return {
    loading,
    chatChannelsEnabled:
      !IS_DESKTOP_BUILD && (config?.chatChannelsEnabled ?? true),
    dataSourceSyncEnabled:
      !IS_DESKTOP_BUILD && (config?.dataSourceSyncEnabled ?? true),
  };
};
