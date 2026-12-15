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

import api from '@/utils/api';
import request from '@/utils/request';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

export interface IDesktopSettings {
  // The directory this process started with. Saving another one does not change
  // it: SQLite, the object store and the logs are already bound to it.
  data_dir: string;
  // The directory recorded in the settings file for the next start. It can
  // differ from data_dir after a save and before a restart.
  saved_data_dir?: string;
  settings_file?: string;
}

export interface ISavedDesktopSettings {
  data_dir: string;
  saved_data_dir?: string;
  settings_file?: string;
  restart_required: boolean;
}

/**
 * The desktop build's working directory. The endpoint exists only there, so the
 * query is disabled elsewhere rather than left to fail.
 */
export const useDesktopSettings = (enabled = true) => {
  const queryClient = useQueryClient();

  const { data, isLoading } = useQuery<IDesktopSettings>({
    queryKey: ['desktop-settings'],
    enabled,
    queryFn: async () => {
      const { data } = await request.get(api.getDesktopSettings);
      return (data?.data ?? { data_dir: '' }) as IDesktopSettings;
    },
  });

  const mutation = useMutation<ISavedDesktopSettings, unknown, string>({
    mutationFn: async (dataDir: string) => {
      const { data } = await request.put(api.updateDesktopSettings, {
        data: { data_dir: dataDir },
      });
      if (data?.code !== 0 || !data?.data) {
        throw new Error(data?.message || 'save failed');
      }
      return data.data as ISavedDesktopSettings;
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['desktop-settings'] });
    },
  });

  return {
    settings: data,
    loading: isLoading,
    save: mutation.mutateAsync,
    saving: mutation.isPending,
  };
};
