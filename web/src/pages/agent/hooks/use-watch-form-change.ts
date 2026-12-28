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
import { useCanvasReadonly } from '../context';
import useGraphStore from '../store';

export function useWatchFormChange(
  id?: string,
  form?: UseFormReturn<any>,
  enableReplacement = false,
) {
  let values = useWatch({ control: form?.control });
  const readOnly = useCanvasReadonly();
  const { updateNodeForm, replaceNodeForm, markNodeFormEdited } = useGraphStore(
    (state) => state,
  );

  useEffect(() => {
    // Manually triggered form updates are synchronized to the canvas.
    // On a read-only canvas the form must never write back: this effect runs
    // once on mount without a dirty check, and disabled controls (e.g. the
    // Radix slider thumb) can still change local RHF state via the keyboard.
    if (readOnly) {
      return;
    }
    if (id) {
      if (form?.formState.isDirty) {
        markNodeFormEdited(id);
      }

      values = form?.getValues() || {};
      const nextValues: any = values;

      (enableReplacement ? replaceNodeForm : updateNodeForm)(id, nextValues);
    }
  }, [
    form?.formState.isDirty,
    id,
    markNodeFormEdited,
    readOnly,
    updateNodeForm,
    values,
  ]);
}
