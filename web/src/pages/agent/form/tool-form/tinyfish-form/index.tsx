import { FormContainer } from '@/components/form-container';
import { Form } from '@/components/ui/form';
import { zodResolver } from '@hookform/resolvers/zod';
import { memo } from 'react';
import { useForm } from 'react-hook-form';
import { z } from 'zod';
import { FormWrapper } from '../../components/form-wrapper';
import {
  TinyFishSearchFormPartialSchema,
  TinyFishSearchWidgets,
} from '../../tinyfish-form';
import { useValues } from '../use-values';
import { useWatchFormChange } from '../use-watch-change';

function TinyFishSearchForm() {
  const values = useValues();

  const FormSchema = z.object(TinyFishSearchFormPartialSchema);

  const form = useForm<z.infer<typeof FormSchema>>({
    defaultValues: values,
    resolver: zodResolver(FormSchema),
  });

  useWatchFormChange(form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <TinyFishSearchWidgets></TinyFishSearchWidgets>
        </FormContainer>
      </FormWrapper>
    </Form>
  );
}

export default memo(TinyFishSearchForm);
