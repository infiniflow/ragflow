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

import { zodResolver } from '@hookform/resolvers/zod';
import { useMemo } from 'react';
import { type DefaultValues, useForm } from 'react-hook-form';
import { type ZodRawShape, z } from 'zod';
import { withTopNDefault } from '../../utils/top-n-default';
import { useValues } from './use-values';
import { useWatchFormChange } from './use-watch-change';

export function useStandardToolForm<T extends ZodRawShape>({
  partialSchema,
  defaultTopN,
  validateOnChange = false,
}: {
  partialSchema: T;
  /** Leave out for a tool without a Top N setting. */
  defaultTopN?: number;
  validateOnChange?: boolean;
}) {
  const persistedValues = useValues();
  const values = useMemo(
    () =>
      defaultTopN === undefined
        ? persistedValues
        : withTopNDefault(persistedValues, defaultTopN),
    [defaultTopN, persistedValues],
  );
  const FormSchema = useMemo(() => z.object(partialSchema), [partialSchema]);

  const form = useForm<z.infer<typeof FormSchema>>({
    defaultValues: values as DefaultValues<z.infer<typeof FormSchema>>,
    resolver: zodResolver(FormSchema),
    mode: validateOnChange ? 'onChange' : undefined,
  });

  useWatchFormChange(form);
  return form;
}
