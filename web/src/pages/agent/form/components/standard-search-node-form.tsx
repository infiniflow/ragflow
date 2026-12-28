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
import { Form } from '@/components/ui/form';
import { zodResolver } from '@hookform/resolvers/zod';
import { type ReactNode, useMemo } from 'react';
import { type DefaultValues, useForm } from 'react-hook-form';
import { type ZodRawShape, z } from 'zod';
import { useFormValues } from '../../hooks/use-form-values';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { buildOutputList } from '../../utils/build-output-list';
import { withTopNDefault } from '../../utils/top-n-default';
import { FormWrapper } from './form-wrapper';
import { Output } from './output';
import { QueryVariable } from './query-variable';

export type StandardSearchInitialValues = {
  top_n: number;
  outputs: Record<string, any>;
  [key: string]: any;
};

export function StandardSearchNodeForm({
  node,
  initialValues,
  partialSchema,
  validateOnChange = false,
  children,
}: INextOperatorForm & {
  initialValues: StandardSearchInitialValues;
  partialSchema: ZodRawShape;
  validateOnChange?: boolean;
  children: ReactNode;
}) {
  const formValues = useFormValues(initialValues, node);
  const defaultValues = useMemo(
    () => withTopNDefault(formValues, initialValues.top_n),
    [formValues, initialValues.top_n],
  );
  const FormSchema = useMemo(
    () => z.object({ query: z.string(), ...partialSchema }),
    [partialSchema],
  );
  const outputList = useMemo(
    () => buildOutputList(initialValues.outputs),
    [initialValues.outputs],
  );

  const form = useForm<z.infer<typeof FormSchema>>({
    defaultValues: defaultValues as DefaultValues<z.infer<typeof FormSchema>>,
    resolver: zodResolver(FormSchema),
    mode: validateOnChange ? 'onChange' : undefined,
  });

  useWatchFormChange(node?.id, form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <QueryVariable></QueryVariable>
          {children}
        </FormContainer>
      </FormWrapper>
      <div className="p-5">
        <Output list={outputList}></Output>
      </div>
    </Form>
  );
}
