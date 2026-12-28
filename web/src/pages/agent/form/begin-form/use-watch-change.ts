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

import { isEmpty, omit } from 'lodash';
import { useEffect } from 'react';
import { UseFormReturn, useWatch } from 'react-hook-form';
import { AgentDialogueMode } from '../../constant';
import { BeginQuery } from '../../interface';
import useGraphStore from '../../store';
import { BeginFormSchemaType } from './schema';

export function transferInputsArrayToObject(inputs: BeginQuery[] = []) {
  return inputs.reduce<Record<string, Omit<BeginQuery, 'key'>>>((pre, cur) => {
    pre[cur.key] = omit(cur, 'key');

    return pre;
  }, {});
}

function transformRequestSchemaToOutput(schema: BeginFormSchemaType['schema']) {
  const outputs: Record<string, any> = {};

  Object.entries(schema || {}).forEach(([key, value]) => {
    if (Array.isArray(value)) {
      for (const cur of value) {
        outputs[`${key}.${cur.key}`] = { type: cur.type };
      }
    }
  });

  return outputs;
}

export function useWatchFormChange(id?: string, form?: UseFormReturn) {
  let values = useWatch({ control: form?.control });
  const updateNodeForm = useGraphStore((state) => state.updateNodeForm);

  useEffect(() => {
    if (id) {
      values = form?.getValues() || {};

      let outputs: Record<string, any> = {};

      // For webhook mode, use schema properties as direct outputs
      // Each property (body, headers, query) should be able to show secondary menu
      if (
        values.mode === AgentDialogueMode.Webhook &&
        !isEmpty(values.schema)
      ) {
        outputs = transformRequestSchemaToOutput(values.schema);
      }

      const nextValues = {
        ...values,
        inputs: transferInputsArrayToObject(values.inputs),
        outputs,
      };

      updateNodeForm(id, nextValues);
    }
  }, [form?.formState.isDirty, id, updateNodeForm, values]);
}
