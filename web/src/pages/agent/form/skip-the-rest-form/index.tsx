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

import { FormContainer } from '@/components/form-container';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { Form } from '@/components/ui/form';
import { NumberInput } from '@/components/ui/input';
import { useTranslate } from '@/hooks/common-hooks';
import { zodResolver } from '@hookform/resolvers/zod';
import { memo, useMemo } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { SkipTheRestOperation, initialSkipTheRestValues } from '../../constant';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { buildOutputList } from '../../utils/build-output-list';
import { FormWrapper } from '../components/form-wrapper';
import { Output } from '../components/output';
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

const SkipTheRestOutputList = buildOutputList(initialSkipTheRestValues.outputs);

function SkipTheRestForm({ node }: INextOperatorForm) {
  const defaultValues = useFormValues(initialSkipTheRestValues, node);

  const form = useForm<z.infer<typeof FormSchema>>({
    defaultValues,
    resolver: zodResolver(FormSchema),
    mode: 'onChange',
  });

  useWatchFormChange(node?.id, form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <QueryVariable></QueryVariable>
          <SkipTheRestWidgets></SkipTheRestWidgets>
        </FormContainer>
      </FormWrapper>
      <div className="p-5">
        <Output list={SkipTheRestOutputList}></Output>
      </div>
    </Form>
  );
}

export default memo(SkipTheRestForm);
