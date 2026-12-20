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

import { GenerateStatus } from '@/constants/knowledge';
import {
  CompilationPresenceKeys,
  useKnowledgeBaseId,
} from '@/hooks/use-knowledge-request';
import { useQueryClient } from '@tanstack/react-query';
import { useDebounceFn } from 'ahooks';
import { useEffect, useRef } from 'react';

// Fires once when a compilation run leaves the Running state, no matter how it
// ended: finished at 100% (Running -> Completed), paused (the task is unbound,
// so the trace resets and Running -> Start), or failed. Views refresh their
// data through this single path so pausing behaves exactly like completion.
// Debounced to fire 1s after the run settles, so the refetch reads final state.
export function useRunEndEffect(
  status: GenerateStatus,
  onRunEnd: () => void = () => {},
) {
  const prevStatusRef = useRef(status);
  const queryClient = useQueryClient();
  const knowledgeBaseId = useKnowledgeBaseId();
  const { run: scheduleRunEnd } = useDebounceFn(onRunEnd, { wait: 2000 });

  useEffect(() => {
    const prevStatus = prevStatusRef.current;
    prevStatusRef.current = status;
    if (
      prevStatus === GenerateStatus.Running &&
      status !== GenerateStatus.Running
    ) {
      queryClient.invalidateQueries({
        queryKey: CompilationPresenceKeys.dataset(knowledgeBaseId),
      });
      scheduleRunEnd();
    }
  }, [status, scheduleRunEnd, queryClient, knowledgeBaseId]);
}
