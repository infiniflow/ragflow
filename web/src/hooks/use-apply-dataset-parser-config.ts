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

import { IApplyDatasetParserConfigResult } from '@/interfaces/database/document';
import { ResponseType } from '@/interfaces/database/base';
import { applyDatasetParserConfig } from '@/services/knowledge-service';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { DocumentKeys } from './document-query-keys';

export function useApplyDatasetParserConfig(datasetId: string) {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: async (parserConfigDefaults?: Record<string, any>) => {
      const { data }: { data: ResponseType<IApplyDatasetParserConfigResult> } =
        await applyDatasetParserConfig(datasetId, parserConfigDefaults);
      if (data.code !== 0) {
        throw new Error(data.message);
      }
      return data.data;
    },
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: DocumentKeys.all() }),
        queryClient.invalidateQueries({ queryKey: DocumentKeys.allFilters() }),
      ]);
    },
  });
}
