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

import { useUpdateMemory } from '@/pages/memories/hooks';
import { IMemory, IMemoryAppDetailProps } from '@/pages/memories/interface';
import { omit } from 'lodash';
import { useCallback, useState } from 'react';

export const useUpdateMemoryConfig = () => {
  const { updateMemory } = useUpdateMemory();
  const [loading, setLoading] = useState(false);
  const onMemoryRenameOk = useCallback(
    async (data: IMemory) => {
      setLoading(true);
      if (data?.id) {
        try {
          // memory_type is part of the payload: it selects which built-in
          // pipeline extracts this memory, and the backend re-renders the
          // stored system prompt when the selection changes. raw is added by
          // the backend, so the form sends only the extraction pipelines.
          const params = omit(data, ['id']);
          await updateMemory({
            id: data.id,
            ...params,
          } as unknown as IMemoryAppDetailProps);
          // if (res && res.data.code === 0) {
          //   message.success(t('message.update_success'));
          // } else {
          //   message.error(t('message.update_fail'));
          // }
        } catch (e) {
          console.error('error', e);
        }
      }
      setLoading(false);
    },
    [updateMemory],
  );
  return { onMemoryRenameOk, loading };
};
