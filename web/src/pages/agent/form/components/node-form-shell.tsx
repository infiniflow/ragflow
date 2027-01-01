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
import { useForm } from 'react-hook-form';
import { type AnyZodObject } from 'zod';
import { useWatchFormChange } from '../../hooks/use-watch-form-change';
import { INextOperatorForm } from '../../interface';
import { buildOutputList } from '../../utils/build-output-list';
import { FormWrapper } from './form-wrapper';
import { Output } from './output';

type NodeFormShellProps = Pick<INextOperatorForm, 'node'> & {
  defaultValues: Record<string, any>;
  schema: AnyZodObject;
  /** Must be a stable reference, such as a module constant. */
  outputs: Parameters<typeof buildOutputList>[0];
  validateOnChange?: boolean;
  /** The fields. They reach the form through its context. */
  children: ReactNode;
};

/** The form state and layout that tool node forms share. */
export function NodeFormShell({
  node,
  defaultValues,
  schema,
  outputs,
  validateOnChange = false,
  children,
}: NodeFormShellProps) {
  const outputList = useMemo(() => buildOutputList(outputs), [outputs]);
  const form = useForm({
    defaultValues,
    resolver: zodResolver(schema),
    mode: validateOnChange ? 'onChange' : undefined,
  });

  useWatchFormChange(node?.id, form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>{children}</FormContainer>
      </FormWrapper>
      <div className="p-5">
        <Output list={outputList}></Output>
      </div>
    </Form>
  );
}
