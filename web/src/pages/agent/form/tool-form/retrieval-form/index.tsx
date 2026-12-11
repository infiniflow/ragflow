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
