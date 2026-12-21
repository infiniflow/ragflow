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

import { RetrievalFrom } from '@/constants/agent';
import { RAGFlowNodeType } from '@/interfaces/database/agent';
import { isEmpty, omit } from 'lodash';
import { useMemo } from 'react';
import { initialRetrievalValues } from '../../constant';

export function useValues(node?: RAGFlowNodeType) {
  const defaultValues = useMemo(
    () => ({
      ...initialRetrievalValues,
    }),
    [],
  );

  const values = useMemo(() => {
    const formData = node?.data?.form as Record<string, any> | undefined;

    if (isEmpty(formData)) {
      return defaultValues;
    }

    // `dataset_ids` is the canonical field name today; older DSLs still
    // persist the dataset list under `kb_ids`, so fold the legacy key in on
    // load to keep the form and the saved DSL on a single field name.
    const legacyKbIds = formData?.kb_ids;

    return omit(
      {
        ...formData,
        dataset_ids: formData?.dataset_ids ?? legacyKbIds ?? [],
        // DSLs saved before Memory support carry neither key. Without a
        // concrete array the Memories select registers no value at all, so
        // the node would round-trip without `memory_ids` and the canvas
        // checklist could never tell it is unbound.
        memory_ids: formData?.memory_ids ?? [],
        retrieval_from: formData?.retrieval_from ?? RetrievalFrom.Dataset,
      },
      'top_k',
    );
  }, [defaultValues, node?.data?.form]);

  return values;
}
