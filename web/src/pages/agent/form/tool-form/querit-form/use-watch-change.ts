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

import { useEffect } from 'react';
import { UseFormReturn, useWatch } from 'react-hook-form';
import useGraphStore from '../../../store';
import { validateQueritAgentFormValuesForPersistence } from './utils';

export function useQueritAgentFormChange(form?: UseFormReturn<any>) {
  const values = useWatch({ control: form?.control });
  const clickedToolId = useGraphStore((state) => state.clickedToolId);
  const clickedNodeId = useGraphStore((state) => state.clickedNodeId);
  const findUpstreamNodeById = useGraphStore(
    (state) => state.findUpstreamNodeById,
  );
  const updateAgentToolById = useGraphStore(
    (state) => state.updateAgentToolById,
  );

  useEffect(() => {
    const agentNode = findUpstreamNodeById(clickedNodeId);
    if (!agentNode || !form?.formState.isDirty) {
      return;
    }

    const nextValues = validateQueritAgentFormValuesForPersistence(
      form.getValues(),
    );
    if (nextValues) {
      updateAgentToolById(agentNode, clickedToolId, {
        params: nextValues,
      });
    }
  }, [
    clickedNodeId,
    clickedToolId,
    findUpstreamNodeById,
    form,
    form?.formState.isDirty,
    updateAgentToolById,
    values,
  ]);
}
