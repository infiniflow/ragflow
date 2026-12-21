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

import { RAGFlowNodeType } from '@/interfaces/database/agent';
import { initialScoredSwitchValues } from '../../constant';
import { useMemo } from 'react';
import { v4 as uuid } from 'uuid';

export function useValues(node?: RAGFlowNodeType) {
  return useMemo(() => {
    const formData = (node?.data?.form ?? {}) as Record<string, any>;
    const rawItems = Array.isArray(formData.items) ? formData.items : [];
    const options = Array.isArray(formData.options) ? formData.options : [];
    const items =
      rawItems.length > 0
        ? rawItems
        : options.map((option: Record<string, any>) => ({
            name: option?.name ?? '',
            description: option?.description ?? '',
            uuid: option?.uuid || uuid(),
          }));
    return {
      ...initialScoredSwitchValues,
      ...formData,
      items,
      field_mode: formData.field_mode === true,
      reference_date: formData.reference_date ?? '',
      include_quantiles: formData.include_quantiles === true,
      return_state_text: formData.return_state_text === true,
      escalate_enabled: formData.escalate_enabled !== false,
    };
  }, [node]);
}
