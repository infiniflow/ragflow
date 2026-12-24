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
import { memo, useMemo } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { FormWrapper } from '../../components/form-wrapper';
import {
  GainflowWidgets,
  useGainflowFormPartialSchema,
  withGainflowTopNDefault,
} from '../../gainflow-form';
import { useValues } from '../use-values';
import { useWatchFormChange } from '../use-watch-change';

function GainflowForm() {
  const persistedValues = useValues();
  const values = useMemo(
    () => withGainflowTopNDefault(persistedValues),
    [persistedValues],
  );

  const partialSchema = useGainflowFormPartialSchema();
  const FormSchema = useMemo(() => z.object(partialSchema), [partialSchema]);

  const form = useForm<z.infer<typeof FormSchema>>({
    defaultValues: values,
    resolver: zodResolver(FormSchema),
    mode: 'onChange',
  });

  useWatchFormChange(form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <GainflowWidgets></GainflowWidgets>
        </FormContainer>
      </FormWrapper>
    </Form>
  );
}

export default memo(GainflowForm);
