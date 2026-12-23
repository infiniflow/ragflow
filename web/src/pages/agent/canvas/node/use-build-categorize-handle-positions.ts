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
import { useUpdateNodeInternals } from '@xyflow/react';
import { get } from 'lodash';
import { useEffect, useMemo } from 'react';
import { z } from 'zod';
import { useCreateCategorizeFormSchema } from '../../form/categorize-form/use-form-schema';

export const useBuildCategorizeHandlePositions = ({
  data,
  id,
}: {
  id: string;
  data: RAGFlowNodeType['data'];
}) => {
  const updateNodeInternals = useUpdateNodeInternals();

  const FormSchema = useCreateCategorizeFormSchema();

  type FormSchemaType = z.infer<typeof FormSchema>;

  const items: Required<FormSchemaType['items']> = useMemo(() => {
    return get(data, `form.items`, []);
  }, [data]);

  const positions = useMemo(() => {
    const list: Array<{
      top: number;
      name: string;
      uuid: string;
    }> &
      Required<FormSchemaType['items']> = [];

    items.forEach((x, idx) => {
      list.push({
        ...x,
        top: idx === 0 ? 86 : list[idx - 1].top + 8 + 24,
      });
    });

    return list;
  }, [items]);

  useEffect(() => {
    updateNodeInternals(id);
  }, [id, updateNodeInternals, items]);

  return { positions };
};
