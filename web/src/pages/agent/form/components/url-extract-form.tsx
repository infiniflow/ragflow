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

import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form';
import { useTranslate } from '@/hooks/common-hooks';
import { type ReactNode, useId, useMemo } from 'react';
import { type ZodRawShape, z } from 'zod';
import { useFormValues } from '../../hooks/use-form-values';
import { INextOperatorForm } from '../../interface';
import { type buildOutputList } from '../../utils/build-output-list';
import { NodeFormShell } from './node-form-shell';
import { PromptEditor } from './prompt-editor';

type UrlExtractFormProps = Pick<INextOperatorForm, 'node'> & {
  /** Must be a stable reference, such as a module constant. */
  initialValues: Record<string, any> & {
    outputs: Parameters<typeof buildOutputList>[0];
  };
  /** The settings besides `url`. Must be a stable reference. */
  partialSchema: ZodRawShape;
  /** Label key in `flow`. The tooltip uses the same key with a `Tip` suffix. */
  urlLabelKey: string;
  /** The fields for the settings in `partialSchema`. */
  children: ReactNode;
};

/** Node form of a tool that reads one page, given by a `url` setting. */
export function UrlExtractForm({
  node,
  initialValues,
  partialSchema,
  urlLabelKey,
  children,
}: UrlExtractFormProps) {
  const { t } = useTranslate('flow');
  const urlLabelId = useId();
  const FormSchema = useMemo(
    () => z.object({ ...partialSchema, url: z.string().min(1) }),
    [partialSchema],
  );
  const defaultValues = useFormValues(initialValues, node);

  return (
    <NodeFormShell
      node={node}
      defaultValues={defaultValues}
      schema={FormSchema}
      outputs={initialValues.outputs}
      validateOnChange
    >
      {children}
      <FormField
        name="url"
        render={({ field }) => (
          <FormItem>
            <FormLabel
              id={urlLabelId}
              required
              tooltip={t(`${urlLabelKey}Tip`)}
            >
              {t(urlLabelKey)}
            </FormLabel>
            <FormControl>
              <PromptEditor
                {...field}
                aria-labelledby={urlLabelId}
                aria-required
                multiLine={false}
                showToolbar={false}
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
    </NodeFormShell>
  );
}
