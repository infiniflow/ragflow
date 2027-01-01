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

import { SelectWithSearch } from '@/components/originui/select-with-search';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { NumberInput } from '@/components/ui/input';
import { useTranslate } from '@/hooks/common-hooks';
import { memo, useMemo } from 'react';
import { z } from 'zod';
import { SkipTheRestOperation, initialSkipTheRestValues } from '../../constant';
import { useFormValues } from '../../hooks/use-form-values';
import { INextOperatorForm } from '../../interface';
import { NodeFormShell } from '../components/node-form-shell';
import { QueryVariable } from '../components/query-variable';

const OperationLabelKeys: Record<SkipTheRestOperation, string> = {
  [SkipTheRestOperation.Find]: 'skipTheRestOperationFind',
  [SkipTheRestOperation.Cost]: 'skipTheRestOperationCost',
  [SkipTheRestOperation.Compare]: 'skipTheRestOperationCompare',
};

// The backend refuses a larger team, see skipTheRestMaxPeople in
// internal/agent/tool/skip_the_rest.go.
const MaxPeople = 100000;

export const SkipTheRestFormPartialSchema = {
  operation: z.string().optional(),
  people: z.coerce.number().int().min(0).max(MaxPeople),
};

const FormSchema = z.object({
  query: z.string(),
  ...SkipTheRestFormPartialSchema,
});

export function SkipTheRestWidgets() {
  const { t } = useTranslate('flow');

  const operationOptions = useMemo(
    () =>
      Object.values(SkipTheRestOperation).map((x) => ({
        value: x,
        label: t(OperationLabelKeys[x]),
      })),
    [t],
  );

  return (
    <>
      <RAGFlowFormItem
        name="operation"
        label={t('skipTheRestOperation')}
        tooltip={t('skipTheRestOperationTip')}
      >
        <SelectWithSearch options={operationOptions} />
      </RAGFlowFormItem>
      <RAGFlowFormItem
        name="people"
        label={t('skipTheRestPeople')}
        tooltip={t('skipTheRestPeopleTip')}
      >
        {(field) => (
          <NumberInput
            min={0}
            max={MaxPeople}
            step={1}
            {...field}
            // The form is saved on every change, so only a size that the
            // backend takes may reach it.
            onChange={(value) =>
              field.onChange(
                Math.min(Math.max(Math.trunc(Number(value)), 0), MaxPeople),
              )
            }
          ></NumberInput>
        )}
      </RAGFlowFormItem>
    </>
  );
}

function SkipTheRestForm({ node }: INextOperatorForm) {
  const defaultValues = useFormValues(initialSkipTheRestValues, node);

  return (
    <NodeFormShell
      node={node}
      defaultValues={defaultValues}
      schema={FormSchema}
      outputs={initialSkipTheRestValues.outputs}
      validateOnChange
    >
      <QueryVariable></QueryVariable>
      <SkipTheRestWidgets></SkipTheRestWidgets>
    </NodeFormShell>
  );
}

export default memo(SkipTheRestForm);
