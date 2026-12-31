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

import { Form } from '@/components/ui/form';
import {
  useRevalidateStaleDatasetIds,
  useStaleDatasetFormSchema,
} from '@/hooks/use-stale-dataset-validation';

import { zodResolver } from '@hookform/resolvers/zod';
import { omit } from 'lodash';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { DescriptionField } from '../../components/description-field';
import { FormWrapper } from '../../components/form-wrapper';
import {
  MemoryDatasetForm,
  RetrievalAdvancedSettings,
  RetrievalPartialSchema,
  refineRetrievalBindings,
} from '../../retrieval-form/next';
import { useValues } from '../use-values';
import { useWatchFormChange } from '../use-watch-change';

export const FormSchema = z
  .object({
    ...RetrievalPartialSchema,
    description: z.string().optional(),
  })
  .superRefine(refineRetrievalBindings);

const RetrievalForm = () => {
  const defaultValues = omit(useValues(), 'top_k');

  const { formSchema, datasetsFetched } = useStaleDatasetFormSchema(
    FormSchema,
    defaultValues?.dataset_ids,
  );

  const form = useForm({
    defaultValues: defaultValues,
    resolver: zodResolver(formSchema),
    mode: 'onChange',
  });

  useWatchFormChange(form);

  useRevalidateStaleDatasetIds(form, datasetsFetched);

  return (
    <Form {...form}>
      <FormWrapper>
        <DescriptionField></DescriptionField>
        <MemoryDatasetForm></MemoryDatasetForm>
        <RetrievalAdvancedSettings></RetrievalAdvancedSettings>
      </FormWrapper>
    </Form>
  );
};

export default RetrievalForm;
