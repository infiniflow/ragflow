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

import { type ReactNode, useMemo } from 'react';
import { type ZodRawShape, z } from 'zod';
import { useFormValues } from '../../hooks/use-form-values';
import { INextOperatorForm } from '../../interface';
import { withTopNDefault } from '../../utils/top-n-default';
import { NodeFormShell } from './node-form-shell';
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
  hideQuery = false,
  children,
}: INextOperatorForm & {
  initialValues: StandardSearchInitialValues;
  partialSchema: ZodRawShape;
  validateOnChange?: boolean;
  hideQuery?: boolean;
  children: ReactNode;
}) {
  const formValues = useFormValues(initialValues, node);
  const defaultValues = useMemo(
    () => withTopNDefault(formValues, initialValues.top_n),
    [formValues, initialValues.top_n],
  );
  const FormSchema = useMemo(
    () =>
      z.object({
        ...(hideQuery ? {} : { query: z.string() }),
        ...partialSchema,
      }),
    [partialSchema, hideQuery],
  );

  return (
    <NodeFormShell
      node={node}
      defaultValues={defaultValues}
      schema={FormSchema}
      outputs={initialValues.outputs}
      validateOnChange={validateOnChange}
    >
      {!hideQuery && <QueryVariable></QueryVariable>}
      {children}
    </NodeFormShell>
  );
}
