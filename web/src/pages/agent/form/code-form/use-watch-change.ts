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

import { CodeTemplateStrMap, ProgrammingLanguage } from '@/constants/agent';
import { isEmpty } from 'lodash';
import { useCallback, useEffect } from 'react';
import { UseFormReturn, useWatch } from 'react-hook-form';
import useGraphStore from '../../store';
import { FormSchemaType } from './schema';
import {
  buildDefaultCodeOutput,
  hasLegacyMultiOutputs,
  serializeCodeOutputContract,
} from './utils';

function convertToObject(list: FormSchemaType['arguments'] = []) {
  return list.reduce<Record<string, string>>((pre, cur) => {
    pre[cur.name] = cur.type;

    return pre;
  }, {});
}

export function useWatchFormChange(
  id?: string,
  form?: UseFormReturn<FormSchemaType>,
) {
  const watchedValues = useWatch({ control: form?.control });
  const updateNodeForm = useGraphStore((state) => state.updateNodeForm);
  const getNode = useGraphStore((state) => state.getNode);

  useEffect(() => {
    // Manually triggered form updates are synchronized to the canvas
    if (id) {
      const values = form?.getValues() || watchedValues || {};
      const currentOutputs = getNode(id)?.data?.form?.outputs;
      const shouldPreserveLegacyOutputs =
        hasLegacyMultiOutputs(currentOutputs) &&
        isEmpty(form?.formState.dirtyFields?.output);
      const hasCompleteOutputContract =
        !!values?.output?.name?.trim() && !!values?.output?.type?.trim();
      const nextValues: any = {
        ...values,
        arguments: convertToObject(
          values?.arguments as FormSchemaType['arguments'],
        ),
        outputs: shouldPreserveLegacyOutputs
          ? currentOutputs
          : hasCompleteOutputContract
            ? serializeCodeOutputContract({
                name: values.output?.name?.trim() ?? '',
                type: values.output?.type?.trim() ?? '',
              })
            : (currentOutputs ??
              serializeCodeOutputContract(buildDefaultCodeOutput())),
      };
      delete nextValues.output;

      updateNodeForm(id, nextValues);
    }
  }, [
    form?.formState.dirtyFields?.output,
    form?.formState.isDirty,
    form,
    getNode,
    id,
    updateNodeForm,
    watchedValues,
  ]);
}

export function useHandleLanguageChange(
  id?: string,
  form?: UseFormReturn<FormSchemaType>,
) {
  const updateNodeForm = useGraphStore((state) => state.updateNodeForm);

  const handleLanguageChange = useCallback(
    (lang: string) => {
      if (id) {
        const script = CodeTemplateStrMap[lang as ProgrammingLanguage];
        form?.setValue('script', script);
        if (
          !form?.getValues('output')?.name ||
          !form?.getValues('output')?.type
        ) {
          form?.setValue('output', buildDefaultCodeOutput(), {
            shouldDirty: true,
          });
        }
        updateNodeForm(id, script, ['script']);
      }
    },
    [form, id, updateNodeForm],
  );

  return handleLanguageChange;
}
