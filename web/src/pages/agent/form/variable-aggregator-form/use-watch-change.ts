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

import { isEqual } from 'lodash';
import { useEffect } from 'react';
import { UseFormReturn, useWatch } from 'react-hook-form';
import useGraphStore from '../../store';
import { VariableAggregatorFormSchemaType } from './schema';

export function useWatchFormChange(
  id?: string,
  form?: UseFormReturn<VariableAggregatorFormSchemaType>,
) {
  const values = useWatch({ control: form?.control });
  const { getNode, replaceNodeForm } = useGraphStore((state) => state);

  useEffect(() => {
    if (!id) {
      return;
    }

    const outputs = values.groups?.reduce(
      (pre, cur) => {
        if (cur.group_name) {
          pre[cur.group_name] = {
            type: cur.type,
          };
        }

        return pre;
      },
      {} as Record<string, Record<string, any>>,
    );

    const nextValues = { ...values, outputs: outputs ?? {} };

    // Gate on divergence from the store rather than formState.isDirty:
    // isDirty compares against the mount-time defaultValues snapshot, so
    // returning to it (add a group, then remove it) reads as "clean" and
    // the deletion would never reach the store.
    if (!isEqual(getNode(id)?.data.form, nextValues)) {
      replaceNodeForm(id, nextValues);
    }
  }, [getNode, id, replaceNodeForm, values]);
}
