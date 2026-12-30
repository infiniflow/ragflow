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

import { fetchSoMarkAuthStatus } from '@/services/somark-service';
import { useQuery } from '@tanstack/react-query';

/** How a saved SoMark instance is authenticated. */
export interface SoMarkAuthStatus {
  method: 'sign_in' | 'api_key' | 'oxr' | 'none';
  project_name?: string;
  base_url?: string;
  /** When the sign-in ends, in Unix seconds; absent once it is over. */
  expires_at?: number;
}

export const SoMarkKeys = {
  /** Every instance of the provider. */
  authStatuses: (providerName: string) =>
    ['somarkAuthStatus', providerName] as const,
  authStatus: (providerName: string, instanceName: string) =>
    ['somarkAuthStatus', providerName, instanceName] as const,
};

export const useSoMarkAuthStatus = (
  providerName: string,
  instanceName: string,
  enabled: boolean,
) =>
  useQuery({
    queryKey: SoMarkKeys.authStatus(providerName, instanceName),
    enabled,
    // Saving a key on the card changes the answer: ask again on each mount.
    gcTime: 0,
    queryFn: async (): Promise<SoMarkAuthStatus | undefined> => {
      const { data } = await fetchSoMarkAuthStatus({
        provider_name: providerName,
        instance_name: instanceName,
      });
      return data?.code === 0 ? data.data : undefined;
    },
  });
